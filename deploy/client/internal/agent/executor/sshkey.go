// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/minzo/internal/protocol"
)

// SshKeySetup@1 (docs/tasks/SshKeySetup.md, ADR 0028). What it adds to the agent user's ssh
// files and the ssh-agent it starts are undone when the job ends (atJobEnd).
// shortcut: the known_hosts line and the config entry go into the agent user's own files, which
// two agents on one machine under one user share, and an agent that dies mid-job leaves them
// there; give each job its own ssh config through GIT_SSH_COMMAND or an ssh wrapper on PATH when
// several agents share a user (TD-168).
// shortcut: ssh-agent must print its variables for -s and ssh-add must run a sh askpass script, so
// on Windows only Git for Windows' OpenSSH works, not the system OpenSSH service; talk to the
// Windows agent's named pipe when Windows pipelines need the system one (TD-169).
func init() {
	taskRunners["SshKeySetup@1"] = runSshKeySetup
}

// askpass answers a passphrase or password prompt of ssh, scp, sftp or ssh-add from
// ASKPASS_SECRET. ssh-add asks again after a wrong passphrase, with a "Bad passphrase" prompt,
// until the answer is empty, so that prompt gets none and ends it; ssh, scp and sftp ask once
// with NumberOfPasswordPrompts=1.
const askpass = `#!/bin/sh
case "$1" in "Bad passphrase"*) exit 1;; esac
[ -n "$ASKPASS_SECRET" ] || exit 1
printf '%s\n' "$ASKPASS_SECRET"
`

// askpassEnv is env with the askpass script at script answering the OpenSSH tools' prompts
// with secret.
func askpassEnv(env []string, script, secret string) []string {
	out := append(slices.Clip(env), "SSH_ASKPASS="+script, "SSH_ASKPASS_REQUIRE=force", "ASKPASS_SECRET="+secret)
	if envValue(env, "DISPLAY") == "" {
		out = append(out, "DISPLAY=none") // before OpenSSH 8.4 the tools use SSH_ASKPASS only with a DISPLAY
	}
	return out
}

var sshAgentVar = regexp.MustCompile(`(SSH_AUTH_SOCK|SSH_AGENT_PID)=([^;]+);`)

func runSshKeySetup(ctx context.Context, s *stepRun) (string, error) {
	hostLine := strings.TrimSpace(s.inputs["knownHostsEntry"])
	if hostLine == "" {
		return "", errors.New("the input knownHostsEntry is required")
	}
	// One host key line only: an embedded newline could add a second known_hosts directive, such as
	// a @cert-authority line that trusts an attacker key for every host (F11).
	if strings.ContainsAny(hostLine, "\r\n") {
		return "", errors.New("the input knownHostsEntry holds a line break; it must be a single host key line")
	}
	ref := s.inputs["sshKeySecureFile"]
	if ref == "" {
		return "", errors.New("the input sshKeySecureFile is required")
	}
	config := boolInput(s, "addEntryToConfig", false)
	alias, hostname := s.inputs["configHostAlias"], s.inputs["configHostname"]
	if config && (alias == "" || hostname == "") {
		return "", errors.New("the inputs configHostAlias and configHostname are required when addEntryToConfig = true")
	}
	// A line break in any config input would add arbitrary ssh directives (ProxyCommand, Match exec)
	// to the shared ~/.ssh/config that later steps and jobs read, so refuse it (F11).
	if config {
		for name, v := range map[string]string{"configHostAlias": alias, "configHostname": hostname,
			"configUser": s.inputs["configUser"], "configPort": s.inputs["configPort"]} {
			if strings.ContainsAny(v, "\r\n") {
				return "", fmt.Errorf("the input %s %q holds a line break", name, v)
			}
		}
	}
	agentExe, err := stepLookPath(s, "ssh-agent")
	if err != nil {
		return "", err
	}
	addExe, err := stepLookPath(s, "ssh-add")
	if err != nil {
		return "", err
	}
	pass := s.inputs["sshPassphrase"]
	s.m.Add(pass)

	sf, err := fetchSecureFile(ctx, s, ref)
	if err != nil {
		return "", err
	}
	// A name of its own, so deleting it spares the file a SecureFileDownload@1 step wrote.
	key, err := writeTemp(s.temp, "sshkey-*", sf.Content)
	if err != nil {
		return "", fmt.Errorf("write the key of secure file '%s': %w", ref, err)
	}
	s.log("Downloaded secure file " + sf.Name + " to " + key)
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		return "", err
	}
	if err := s.appendUntilJobEnd(filepath.Join(sshDir, "known_hosts"), hostLine); err != nil {
		return "", fmt.Errorf("add the host to known_hosts: %w", err)
	}

	// Only an agent an earlier step of this job started is reused, never one the agent inherited.
	s.j.endsMu.Lock()
	agentVars := s.j.sshAgent
	s.j.endsMu.Unlock()
	if agentVars != nil {
		s.log("Adding the key to the ssh-agent an earlier step started")
	} else if agentVars, err = startSshAgent(s, agentExe, addExe); err != nil {
		return "", err
	}
	env := append(slices.Clip(s.env), agentVars...)

	ask, err := writeTemp(s.temp, "askpass-*.sh", []byte(askpass))
	if err == nil {
		err = os.Chmod(ask, 0o700)
	}
	if err != nil {
		return "", fmt.Errorf("write the askpass script: %w", err)
	}
	defer os.Remove(ask)
	addEnv := askpassEnv(env, ask, pass)
	// The key leaves the agent once the job can no longer run, should the job end not stop it.
	// shortcut: a job without a timeout keeps its keys for at most 24 hours, take the server's
	// longest job time once the job message carries one (TD-174)
	life := 24 * time.Hour
	if c := s.j.ctl; c.timeout > 0 {
		life = time.Until(c.received.Add(c.timeout + c.cancelTimeout))
	}
	lifetime := strconv.Itoa(max(int(life.Seconds()), 1))
	if res, err := runCLI(s, []string{addExe, "-t", lifetime, key}, s.workDir, addEnv); err != nil || res != protocol.Succeeded {
		return res, err
	}

	if !config {
		return protocol.Succeeded, os.Remove(key) // the agent holds it now
	}
	if pub := strings.TrimSpace(s.inputs["sshPublicKey"]); pub != "" {
		if err := os.WriteFile(key+".pub", []byte(pub+"\n"), 0o644); err != nil {
			return "", err
		}
	}
	entry := "Host " + alias + "\n  HostName " + hostname + "\n"
	if u := s.inputs["configUser"]; u != "" {
		entry += "  User " + u + "\n"
	}
	if p := s.inputs["configPort"]; p != "" {
		entry += "  Port " + p + "\n"
	}
	entry += `  IdentityFile "` + key + `"`
	if err := s.appendUntilJobEnd(filepath.Join(sshDir, "config"), entry); err != nil {
		return "", fmt.Errorf("add the host entry to the ssh config: %w", err)
	}
	s.log("Added the ssh config entry Host " + alias + " for the rest of the job")
	return protocol.Succeeded, nil
}

// startSshAgent starts the job's ssh-agent, has the later steps use it and the job end stop it,
// and returns its SSH_AUTH_SOCK and SSH_AGENT_PID as NAME=value.
func startSshAgent(s *stepRun, agentExe, addExe string) ([]string, error) {
	argv := []string{agentExe, "-s"}
	s.command(argv)
	out, r, err := capture(s, argv, s.env)
	if err == nil && r.exitCode != 0 {
		err = fmt.Errorf("ssh-agent exited with code %d", r.exitCode)
	}
	if err != nil {
		return nil, err
	}
	agentEnv := map[string]string{}
	for _, m := range sshAgentVar.FindAllStringSubmatch(strings.Join(out, "\n"), -1) {
		agentEnv[m[1]] = m[2]
	}
	if agentEnv["SSH_AUTH_SOCK"] == "" || agentEnv["SSH_AGENT_PID"] == "" {
		return nil, fmt.Errorf("ssh-agent printed no SSH_AUTH_SOCK and SSH_AGENT_PID: %q", out)
	}
	var vars []string
	for _, k := range []string{"SSH_AUTH_SOCK", "SSH_AGENT_PID"} {
		vars = append(vars, k+"="+agentEnv[k])
		s.setJobEnv(k, agentEnv[k])
	}
	env := append(slices.Clip(s.env), vars...)
	s.j.endsMu.Lock()
	s.j.sshAgent = vars
	s.j.endsMu.Unlock()
	s.atJobEnd(func() error {
		cmd := exec.Command(agentExe, "-k")
		cmd.Env = env
		if b, err := cmd.CombinedOutput(); err != nil {
			// On Windows the step's Job Object ends the agent with the job's other processes
			// first; ssh-add's code 2 says no agent answers on the socket any more.
			list := exec.Command(addExe, "-l")
			list.Env = env
			var exit *exec.ExitError
			if lerr := list.Run(); errors.As(lerr, &exit) && exit.ExitCode() == 2 {
				return nil
			}
			return fmt.Errorf("the ssh-agent of SshKeySetup@1 could not be stopped: %v: %s", err, bytes.TrimSpace(b))
		}
		return nil
	})
	s.log("Started ssh-agent " + agentEnv["SSH_AGENT_PID"] + " for the rest of the job")
	return vars, nil
}

// atJobEnd has the job call undo when it ends, after its processes were stopped, last added
// first; an error becomes a warning of the job.
func (s *stepRun) atJobEnd(undo func() error) {
	s.j.endsMu.Lock()
	defer s.j.endsMu.Unlock()
	s.j.ends = append(s.j.ends, undo)
}

// appendUntilJobEnd appends text as whole lines to file, created readable by the agent's user
// only, and removes them when the job ends. Text the file already holds as whole lines is left
// as it is, then and at the end.
func (s *stepRun) appendUntilJobEnd(file, text string) error {
	old, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	norm := "\n" + strings.ReplaceAll(string(old), "\r\n", "\n") + "\n"
	if strings.Contains(norm, "\n"+text+"\n") {
		return nil
	}
	add := text + "\n"
	if len(old) > 0 && !bytes.HasSuffix(old, []byte("\n")) {
		add = "\n" + add
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(add)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	s.atJobEnd(func() error {
		b, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("remove the lines SshKeySetup@1 added to %s: %w", file, err)
		}
		if i := bytes.LastIndex(b, []byte(add)); i >= 0 {
			return os.WriteFile(file, append(b[:i:i], b[i+len(add):]...), 0o600)
		}
		return nil
	})
	return nil
}
