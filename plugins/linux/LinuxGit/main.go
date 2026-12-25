// SPDX-License-Identifier: Apache-2.0

// LinuxGit clones a git repo on the agent's machine, or brings a clone to a branch, tag or commit.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
)

// The task's own binary is also git's askpass and ssh helper; these variables tell it so.
const (
	helperEnv = "MZ_LINUXGIT_HELPER"
	userEnv   = "MZ_LINUXGIT_USER"
	passEnv   = "MZ_LINUXGIT_PASSWORD"
	sshEnv    = "MZ_LINUXGIT_SSH_ARGS"
)

func main() {
	if os.Getenv(helperEnv) == "1" {
		os.Exit(helper(os.Args[1:]))
	}
	task.Main(func(r *task.Run) error { return run(r, newGit) })
}

// helper answers git's askpass prompt, or runs ssh with the task's options. git starts an askpass
// program with one argument, the prompt, and an ssh program with the host and the remote command.
// Nothing runs through a shell, so key paths and ssh options are never parsed as shell text.
func helper(args []string) int {
	if len(args) == 1 {
		if strings.HasPrefix(args[0], "Username") {
			fmt.Println(os.Getenv(userEnv))
		} else {
			fmt.Println(os.Getenv(passEnv))
		}
		return 0
	}
	var opts []string
	if s := os.Getenv(sshEnv); s != "" {
		opts = strings.Split(s, "\n")
	}
	cmd := exec.Command("ssh", append(opts, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		return ee.ExitCode()
	case err != nil:
		fmt.Fprintln(os.Stderr, err)
		return 255
	}
	return 0
}

// git is the real runner: the program found on PATH and the environment the inputs ask for.
type git struct {
	exe string
	env []string
}

func newGit(in inputs) (runner, error) {
	exe, err := exec.LookPath(in.exe)
	if err != nil {
		return nil, fmt.Errorf("git is not installed on the agent's machine (%s not found): install git, or set the input executable", in.exe)
	}
	env := []string{"LC_ALL=C", "GIT_TERMINAL_PROMPT=0"}
	if in.user != "" || len(in.sshArgs) > 0 {
		self, err := os.Executable()
		if err != nil {
			return nil, err
		}
		env = append(env, helperEnv+"=1")
		if in.user != "" { // credentials taken out of the URL
			env = append(env, "GIT_ASKPASS="+self, userEnv+"="+in.user, passEnv+"="+in.pass)
		}
		if len(in.sshArgs) > 0 {
			os.Unsetenv("GIT_SSH_COMMAND") // git would prefer a job's own one to GIT_SSH, losing the options
			// BatchMode: with no one to answer, ssh fails instead of waiting for a passphrase.
			env = append(env, "GIT_SSH="+self, "GIT_SSH_VARIANT=ssh", sshEnv+"="+strings.Join(append([]string{"-o", "BatchMode=yes"}, in.sshArgs...), "\n"))
		}
	}
	return &git{exe: exe, env: env}, nil
}

func (g *git) read(args ...string) (string, string, error) {
	cmd := exec.Command(g.exe, args...)
	cmd.Env = append(os.Environ(), g.env...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), errOut.String(), errors.New(msg)
	}
	return out.String(), errOut.String(), nil
}

func (g *git) change(r *task.Run, args ...string) error {
	_, err := cmdrun.Run(r, cmdrun.Cmd{Argv: append([]string{g.exe}, args...), Env: g.env})
	return err
}
