// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"minzo.dev/minzo/internal/protocol"
)

// SshCommand@1 and SshFileCopy@1 (docs/tasks/SshCommand.md, docs/tasks/SshFileCopy.md, ADR 0028)
// drive the OpenSSH client on the step's PATH (ssh, scp, sftp) without the agent user's ssh
// config, keys or ssh-agent: a known_hosts file, the key and an askpass script of the step's own,
// in a folder of Agent.TempDirectory that the step end removes. A passphrase or password reaches
// ssh through the askpass script, which prints it from the environment, never through argv.
// shortcut: the askpass script is a sh script, so on Windows a connection with a passphrase or a
// password needs Git for Windows' OpenSSH first on the PATH, and the key file gets the temp
// folder's ACL, which Windows' own OpenSSH may call too open; write a .cmd askpass and set the
// file's ACL when Windows agents need Windows' OpenSSH (TD-204).
// shortcut: SshCommand opens one ssh connection per command line, and SshFileCopy uploads in one
// sftp session one file after another, ignoring concurrentUploads and delayBetweenUploads; use
// one multiplexed connection and parallel sftp sessions when the time to connect or upload
// matters (TD-205).
func init() {
	taskRunners["SshCommand@1"] = runSshCommand
	taskRunners["SshFileCopy@1"] = runSshFileCopy
}

// sshTarget is how every ssh, scp and sftp run of a step reaches the connection's host.
type sshTarget struct {
	host string   // the host name or address, without [] around an IPv6 address
	opts []string // the options ssh, scp and sftp all take
	env  []string
	dir  string // the step's folder for the key, known_hosts and askpass; the caller removes it
}

// remote is host as scp and sftp take it before a ':' or alone: an IPv6 address in [].
func (t *sshTarget) remote() string {
	if strings.Contains(t.host, ":") {
		return "[" + t.host + "]"
	}
	return t.host
}

// sshArgv is ssh running the remote command cmd on t.
func (t *sshTarget) sshArgv(ssh, cmd string) []string {
	return append(append([]string{ssh}, t.opts...), "--", t.host, cmd)
}

// sshConnect reads the sshEndpoint connection and writes the files ssh needs for it.
func sshConnect(s *stepRun) (t *sshTarget, err error) {
	c, err := s.connection("sshEndpoint", "ssh")
	if err == nil && c == nil {
		err = errors.New("the input sshEndpoint is required")
	}
	if err != nil {
		return nil, err
	}
	name := s.inputs["sshEndpoint"]
	u, err := url.Parse(strings.TrimSpace(c.URL))
	if err != nil || u.Scheme != "ssh" || u.Hostname() == "" {
		return nil, fmt.Errorf("connection '%s': '%s' is not an ssh://host[:port] URL", name, c.URL)
	}
	a := c.Auth
	if a.Username == "" {
		return nil, fmt.Errorf("connection '%s' has no username", name)
	}
	if (a.PrivateKey == "") == (a.Password == "") {
		return nil, fmt.Errorf("connection '%s' must hold a private key or a password, not both", name)
	}
	ms, err := strconv.Atoi(strings.TrimSpace(inputOr(s, "readyTimeout", "20000")))
	if err != nil || ms <= 0 {
		return nil, fmt.Errorf("the input readyTimeout is '%s': use a whole number of milliseconds above 0", s.inputs["readyTimeout"])
	}
	dir, err := os.MkdirTemp(s.temp, "ssh-*")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
		}
	}()
	knownHosts := filepath.Join(dir, "known_hosts")
	check := "yes"
	if a.KnownHosts == "" {
		check = "accept-new"
		s.warn(fmt.Sprintf("the host key of %s is not pinned: connection '%s' has no knownHosts, so the key the host offers is trusted", u.Hostname(), name))
	}
	if err := os.WriteFile(knownHosts, []byte(unixText(a.KnownHosts)), 0o600); err != nil {
		return nil, err
	}
	// An empty global file, so a host key in the machine's own one neither counts nor clashes.
	global := filepath.Join(dir, "global_known_hosts")
	if err := os.WriteFile(global, nil, 0o600); err != nil {
		return nil, err
	}
	// ConnectTimeout covers the TCP connect and the SSH handshake, in whole seconds.
	t = &sshTarget{host: u.Hostname(), env: s.env, dir: dir, opts: []string{"-F", "none",
		"-o", "User=" + a.Username, "-o", "Port=" + cmp.Or(u.Port(), "22"),
		"-o", `UserKnownHostsFile="` + filepath.ToSlash(knownHosts) + `"`, "-o", `GlobalKnownHostsFile="` + filepath.ToSlash(global) + `"`,
		"-o", "StrictHostKeyChecking=" + check,
		"-o", "ConnectTimeout=" + strconv.Itoa((ms+999)/1000), "-o", "LogLevel=ERROR",
		"-o", "IdentityAgent=none", "-o", "NumberOfPasswordPrompts=1"}}
	secret := a.Password
	if a.PrivateKey != "" {
		key := filepath.Join(dir, "key")
		if err := os.WriteFile(key, []byte(unixText(a.PrivateKey)), 0o600); err != nil {
			return nil, err
		}
		t.opts = append(t.opts, "-i", key, "-o", "IdentitiesOnly=yes", "-o", "PreferredAuthentications=publickey")
		secret = a.Passphrase
	} else {
		methods := "password"
		if boolInput(s, "interactiveKeyboardAuthentication", false) {
			methods += ",keyboard-interactive"
		}
		t.opts = append(t.opts, "-o", "PubkeyAuthentication=no", "-o", "PreferredAuthentications="+methods)
	}
	if secret == "" {
		t.opts = append(t.opts, "-o", "BatchMode=yes")
		return t, nil
	}
	ask := filepath.Join(dir, "askpass.sh")
	if err := os.WriteFile(ask, []byte(askpass), 0o700); err != nil {
		return nil, err
	}
	// BatchMode=no comes before sftp's -b, which would turn it on: ssh keeps an option's first value.
	t.opts = append(t.opts, "-o", "BatchMode=no")
	t.env = askpassEnv(s.env, ask, secret)
	return t, nil
}

// unixText is text with LF line ends and a final one, as OpenSSH reads keys and known_hosts.
func unixText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text
}

// shQuote quotes v for a POSIX shell.
func shQuote(v string) string { return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'" }

func runSshCommand(_ context.Context, s *stepRun) (string, error) {
	var cmds []string
	var text string // a script to upload and run
	mode := pick(inputOr(s, "runOptions", "commands"), "commands", "script", "inline")
	switch mode {
	case "commands":
		if cmds = lines(s.inputs["commands"]); len(cmds) == 0 {
			return "", errors.New("the input commands is required when runOptions = commands")
		}
	case "script":
		file, err := scriptFile(s, "scriptPath")
		if err != nil {
			return "", err
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		text = string(b)
	case "inline":
		if text = s.inputs["inline"]; strings.TrimSpace(text) == "" {
			return "", errors.New("the input inline is required when runOptions = inline")
		}
	default:
		return "", fmt.Errorf("runOptions '%s' is not commands, script or inline", mode)
	}
	if boolInput(s, "interactiveSession", false) {
		return "", errors.New("interactiveSession: true is not supported: give the remote user passwordless sudo for the commands")
	}
	ssh, err := stepLookPath(s, "ssh")
	if err != nil {
		return "", err
	}
	t, err := sshConnect(s)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(t.dir)
	s.inputs["failOnStderr"] = inputOr(s, "failOnStdErr", "true")
	onLine := s.logLine // remote output is the remote side's, so its logging commands stay text
	if boolInput(s, "enableRemoteLoggingCommands", false) {
		onLine = s.onLine
	}
	if text != "" {
		scp, err := stepLookPath(s, "scp")
		if err != nil {
			return "", err
		}
		// Line ends of a script edited on Windows would break the remote shell.
		local, err := writeTemp(t.dir, "mz-ssh-*", []byte(unixText(text)))
		if err != nil {
			return "", err
		}
		remote := filepath.Base(local) // in the remote user's home folder
		// A relative path from the temp folder, so scp cannot read a drive letter as a host.
		argv := append(append([]string{scp, "-q"}, t.opts...), "./"+remote, t.remote()+":"+remote)
		if res, err := runCLI(s, argv, t.dir, t.env); err != nil || res != protocol.Succeeded {
			return res, err
		}
		run := "chmod +x " + shQuote(remote) + " && " + shQuote("./"+remote) + " " + s.inputs["args"]
		if mode == "inline" {
			run = inputOr(s, "interpreterCommand", "/bin/bash") + " " + shQuote(remote)
		}
		cmds = []string{run + "; rc=$?; rm -f " + shQuote(remote) + "; exit $rc"}
	}
	for _, c := range cmds {
		argv := t.sshArgv(ssh, c)
		s.command(argv)
		if res, err := runLines(s, argv, s.workDir, t.env, "", onLine, nil); err != nil || res != protocol.Succeeded {
			return res, err
		}
	}
	return protocol.Succeeded, nil
}

func runSshFileCopy(_ context.Context, s *stepRun) (string, error) {
	root := s.workDir
	if v := s.inputs["sourceFolder"]; v != "" {
		root = s.underWorkDir(v)
	}
	patterns := inputOr(s, "contents", "**")
	files, err := globFind(root, patterns, false, true)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		msg := fmt.Sprintf("no file under %s matches '%s'", root, strings.Join(lines(patterns), "', '"))
		if boolInput(s, "failOnEmptySource", false) {
			return "", errors.New(msg)
		}
		s.log(msg + ", so nothing was copied")
		return protocol.Succeeded, nil
	}
	win := boolInput(s, "isWindowsOnTarget", false)
	target := remoteFolder(s.inputs["targetFolder"], win)
	if strings.ContainsAny(target, "\r\n") || win && strings.Contains(target, `"`) {
		return "", fmt.Errorf("the targetFolder %q holds a line break, or a \" on a Windows target", target)
	}
	flatten := boolInput(s, "flattenFolders", false)
	dest := map[string]string{} // the path under targetFolder of each file
	for _, f := range files {
		rel, err := filepath.Rel(root, f)
		if err != nil {
			return "", err
		}
		if strings.ContainsAny(f, "\r\n") {
			return "", fmt.Errorf("the file name %q holds a line break, which an sftp batch file cannot", f)
		}
		if rel = filepath.ToSlash(rel); flatten {
			rel = path.Base(rel)
		}
		if prev, dup := dest[rel]; dup {
			return "", fmt.Errorf("%s and %s would both be copied to %s; set flattenFolders: false or narrow contents", prev, f, rel)
		}
		dest[rel] = f
	}
	clean := boolInput(s, "cleanTargetFolder", false)
	if clean && (!ftpCleanable(target) || win && strings.HasSuffix(strings.Trim(target, "/"), ":")) {
		return "", fmt.Errorf("refusing to clean the targetFolder '%s': it is the home folder, a root or has an empty, '.' or '..' part", s.inputs["targetFolder"])
	}
	ssh, err := stepLookPath(s, "ssh")
	if err != nil {
		return "", err
	}
	sftp, err := stepLookPath(s, "sftp")
	if err != nil {
		return "", err
	}
	t, err := sshConnect(s)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(t.dir)
	s.setOutput("changed", "false")
	dir := cmp.Or(target, ".")
	kept, same := 0, 0
	if clean {
		cmd := "[ ! -d " + shQuote(dir) + " ] || find " + shQuote(dir) + " -mindepth 1 -maxdepth 1 ! -name '.*' -exec rm -rf -- {} +"
		if boolInput(s, "cleanHiddenFilesInTarget", false) {
			cmd = strings.Replace(cmd, " ! -name '.*'", "", 1)
		}
		if win {
			cmd = psRemote(dir, psRemoveTree+"Get-ChildItem -LiteralPath %s | ForEach-Object { Remove-Tree $_ }", boolInput(s, "cleanHiddenFilesInTarget", false))
		}
		s.log("Cleaning " + dir + " on " + t.host)
		if res, err := runCLI(s, t.sshArgv(ssh, cmd), s.workDir, t.env); err != nil || res != protocol.Succeeded {
			return res, err
		}
	} else if !boolInput(s, "overwrite", true) {
		cmd := "[ ! -d " + shQuote(dir) + " ] || (cd " + shQuote(dir) + " && find . -type f)"
		if win {
			cmd = psRemote(dir, "Get-ChildItem -LiteralPath %s -Recurse -File -Name", true)
		}
		argv := t.sshArgv(ssh, cmd)
		s.command(argv)
		out, r, err := capture(s, argv, t.env)
		if err == nil && r.exitCode != 0 {
			err = fmt.Errorf("listing %s on %s ended with code %d", dir, t.host, r.exitCode)
		}
		if err != nil {
			return "", err
		}
		for _, l := range out {
			l = strings.TrimPrefix(strings.ReplaceAll(l, `\`, "/"), "./")
			for rel := range dest {
				if rel == l || win && strings.EqualFold(rel, l) {
					s.log("Skipping " + rel + ": it exists in " + dir + " and overwrite is false")
					delete(dest, rel)
					kept++
				}
			}
		}
	} else if same, err = sameOnRemote(s, t, ssh, dir, win, dest); err != nil {
		return "", err
	}
	// sftp's mkdir makes one folder, so each parent comes first; '-' lets one that exists be.
	dirs := map[string]bool{}
	var puts []string
	for rel, f := range dest {
		to := path.Join(target, rel)
		for d := path.Dir(to); d != "." && d != "/" && !dirs[d]; d = path.Dir(d) {
			dirs[d] = true
		}
		puts = append(puts, "put "+sftpQuote(filepath.ToSlash(f))+" "+sftpQuote(to))
	}
	skipped := fmt.Sprintf("skipped %d with the same content and %d that exist because overwrite is false", same, kept)
	if len(puts) == 0 {
		s.log("Copied no files to " + dir + " on " + t.host + ": " + skipped)
		return protocol.Succeeded, nil
	}
	s.setOutput("changed", "true")
	batch := slices.Sorted(func(yield func(string) bool) {
		for d := range dirs {
			if !yield("-mkdir " + sftpQuote(d)) {
				return
			}
		}
	})
	slices.Sort(puts)
	file, err := writeTemp(t.dir, "sftp-*.txt", []byte(strings.Join(append(batch, puts...), "\n")+"\n"))
	if err != nil {
		return "", err
	}
	s.log(fmt.Sprintf("Copying %d files to %s on %s, %s", len(puts), dir, t.host, skipped))
	argv := append(append([]string{sftp}, t.opts...), "-b", file, t.remote())
	return runCLI(s, argv, s.workDir, t.env)
}

// sumBatch caps the quoted file names in one checksum command, so the ssh command line stays
// well under the agent's 32K limit on Windows. sumBatchWin is lower: the Windows OpenSSH server
// runs the command through cmd.exe, which takes 8191 characters, and the base64 of a UTF-16
// script is 8/3 its length.
const sumBatch, sumBatchWin = 6000, 2500

// sameOnRemote drops from dest each file whose copy under dir on the target has the same SHA-256,
// and returns how many it dropped. A command per batch of names prints a mz-sum: line per name,
// - for a file the target lacks or cannot read; a target folder that does not exist prints none.
// Any file without a matching sum is uploaded.
func sameOnRemote(s *stepRun, t *sshTarget, ssh, dir string, win bool, dest map[string]string) (int, error) {
	rels, same, limit := slices.Sorted(maps.Keys(dest)), 0, sumBatch
	if win {
		limit = sumBatchWin
	}
	for len(rels) > 0 {
		var q []string
		size := 0
		for _, r := range rels {
			if len(q) > 0 && size+len(r) > limit {
				break
			}
			if win {
				q = append(q, strings.ReplaceAll(psQuote(r), "%", "%%")) // psRemote formats the script
			} else {
				q = append(q, shQuote(r))
			}
			size += len(q[len(q)-1]) + 2
		}
		batch := rels[:len(q)]
		rels = rels[len(q):]
		// Reading the file on stdin keeps a name that starts with - from being an option; the
		// stderr redirect comes first so a missing file logs nothing.
		cmd := "cd " + shQuote(dir) + " 2>/dev/null || exit 0; for f in " + strings.Join(q, " ") +
			`; do h=$(sha256sum 2>/dev/null <"$f") && echo "mz-sum:${h%% *}" || echo mz-sum:-; done`
		if win {
			cmd = psRemote(dir, "foreach ($f in @("+strings.Join(q, ", ")+")) { $p = Join-Path %s $f; "+
				"if (Test-Path -LiteralPath $p -PathType Leaf) { 'mz-sum:' + (Get-FileHash -LiteralPath $p -Algorithm SHA256).Hash } else { 'mz-sum:-' } }", false)
		}
		argv := t.sshArgv(ssh, cmd)
		s.command(argv)
		out, _, err := capture(s, argv, t.env)
		if err != nil {
			return 0, err
		}
		var sums []string
		for _, l := range out {
			if v, ok := strings.CutPrefix(l, "mz-sum:"); ok {
				sums = append(sums, v)
			}
		}
		if len(sums) != len(batch) {
			continue
		}
		for i, rel := range batch {
			if sums[i] == "-" {
				continue
			}
			if h, err := fileSHA256(dest[rel]); err == nil && strings.EqualFold(h, sums[i]) {
				s.log("Skipping " + rel + ": it has the same content in " + dir)
				delete(dest, rel)
				same++
			}
		}
	}
	return same, nil
}

// remoteFolder is the targetFolder input as sftp and the remote shell take it: relative to the
// remote user's home folder for a leading ~, with / between folders, and no trailing /.
func remoteFolder(v string, win bool) string {
	v = strings.TrimSpace(v)
	if win {
		v = strings.ReplaceAll(v, `\`, "/")
	}
	if v == "~" {
		return ""
	}
	v = strings.TrimPrefix(v, "~/")
	if t := strings.TrimRight(v, "/"); t != "" {
		return t
	}
	return v
}

// psRemote is a Windows PowerShell command line that runs script, with %s the folder dir, when
// dir exists; hidden adds -Force to its Get-ChildItem -LiteralPath %s so hidden items count. The
// script goes as -EncodedCommand (base64 of UTF-16LE), so neither cmd.exe nor PowerShell, either
// of which the Windows OpenSSH server starts, reads any of it.
func psRemote(dir, script string, hidden bool) string {
	if hidden {
		script = strings.Replace(script, "Get-ChildItem -LiteralPath %s", "Get-ChildItem -Force -LiteralPath %s", 1)
	}
	q := psQuote(dir)
	u := utf16.Encode([]rune("if (Test-Path -LiteralPath " + q + ") { " + fmt.Sprintf(script, q) + " }"))
	b := make([]byte, 0, 2*len(u))
	for _, c := range u {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return "powershell -NoProfile -NonInteractive -EncodedCommand " + base64.StdEncoding.EncodeToString(b)
}

// sftpQuote quotes v for an sftp batch file.
func sftpQuote(v string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
}
