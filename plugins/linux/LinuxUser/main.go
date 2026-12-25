// SPDX-License-Identifier: Apache-2.0

// LinuxUser brings a local user account on the agent's machine to the wanted state and settings.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// askpassEnv carries the SSH key passphrase to this program when ssh-keygen runs it as SSH_ASKPASS.
const askpassEnv = "MZ_LINUXUSER_SSH_PASSPHRASE"

func main() {
	// ssh-keygen runs SSH_ASKPASS with one argument, the prompt, and reads the answer from its stdout.
	if p, ok := os.LookupEnv(askpassEnv); ok && len(os.Args) == 2 {
		fmt.Println(p)
		return
	}
	ready = checkReady
	task.Main(func(r *task.Run) error { return run(r, "/", command) })
}

var errNoRoot = errors.New("needs root: run the agent as root")

// checkReady fails when the agent is not root or a tool is not on PATH.
func checkReady(tools ...string) error {
	if os.Geteuid() != 0 {
		return errNoRoot
	}
	for _, t := range tools {
		if _, err := exec.LookPath(t); err != nil {
			return notOnPath(t)
		}
	}
	return nil
}

// notOnPath is the error for a missing tool.
func notOnPath(name string) error {
	return fmt.Errorf("%s is not on PATH: LinuxUser needs the shadow tools useradd, usermod, userdel, chage and chpasswd (the passwd package on Debian, shadow on Alpine, whose busybox adduser is not enough), and ssh-keygen for generateSshKey (openssh-client on Debian, openssh-keygen on Alpine)", name)
}

// command runs a real program with stdin; a failed command returns its output, never its stdin, as the error.
// For ssh-keygen, stdin is the key passphrase: it reaches ssh-keygen through this program as its askpass
// helper, so it is never on a command line, and ssh-keygen needs no terminal.
func command(stdin, name string, args ...string) error {
	if os.Geteuid() != 0 {
		return errNoRoot
	}
	c := exec.Command(name, args...)
	if name == "ssh-keygen" && stdin != "" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		c.Env = append(os.Environ(), "SSH_ASKPASS="+exe, "SSH_ASKPASS_REQUIRE=force", askpassEnv+"="+stdin)
		stdin = ""
	}
	c.Stdin = strings.NewReader(stdin)
	out, err := c.CombinedOutput()
	var ee *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return notOnPath(name)
	case errors.As(err, &ee):
		return fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return err
}
