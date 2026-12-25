// SPDX-License-Identifier: Apache-2.0

// LinuxSubversion checks out, updates, switches or exports a Subversion repo on the agent's machine.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
)

func main() { task.Main(func(r *task.Run) error { return run(r, newSvn) }) }

// svn is the real runner: the program, the options every call gets, and the password for stdin.
type svn struct {
	exe   string
	opts  []string
	stdin string
}

func newSvn(in inputs) (runner, error) {
	exe, err := exec.LookPath(in.exe)
	if err != nil {
		return nil, fmt.Errorf("svn is not installed on the agent's machine (%s not found): install subversion, or set the input executable", in.exe)
	}
	s := &svn{exe: exe, opts: []string{"--non-interactive", "--no-auth-cache"}}
	if in.user != "" {
		s.opts = append(s.opts, "--username", in.user)
	}
	if in.pass != "" {
		out, err := exec.Command(exe, "--version", "--quiet").Output()
		if err != nil {
			return nil, fmt.Errorf("svn --version: %w", err)
		}
		if !atLeast(strings.TrimSpace(string(out)), 1, 10) {
			return nil, fmt.Errorf("svn %s cannot read a password from stdin (that needs 1.10 or later), and the task never puts one on the command line", strings.TrimSpace(string(out)))
		}
		s.opts = append(s.opts, "--password-from-stdin")
		s.stdin = in.pass + "\n"
	}
	if !in.validateCerts {
		s.opts = append(s.opts, "--trust-server-cert-failures=unknown-ca,cn-mismatch,expired,not-yet-valid,other")
	}
	return s, nil
}

// atLeast reports whether version, such as 1.14.5, is major.minor or later.
func atLeast(version string, major, minor int) bool {
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 2 {
		return false
	}
	ma, err1 := strconv.Atoi(parts[0])
	mi, err2 := strconv.Atoi(parts[1])
	return err1 == nil && err2 == nil && (ma > major || ma == major && mi >= minor)
}

// argv puts the shared options after the subcommand.
func (s *svn) argv(args []string) []string {
	return append(append([]string{args[0]}, s.opts...), args[1:]...)
}

func (s *svn) read(args ...string) (string, error) {
	cmd := exec.Command(s.exe, s.argv(args)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	if s.stdin != "" {
		cmd.Stdin = strings.NewReader(s.stdin)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), errors.New(msg)
	}
	return out.String(), nil
}

func (s *svn) change(r *task.Run, args ...string) error {
	_, err := cmdrun.Run(r, cmdrun.Cmd{Argv: append([]string{s.exe}, s.argv(args)...), Stdin: s.stdin, Env: []string{"LC_ALL=C"}})
	return err
}
