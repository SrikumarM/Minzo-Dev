// SPDX-License-Identifier: Apache-2.0

// LinuxPip installs, removes or upgrades Python packages with pip, system-wide or in a virtualenv.
package main

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error { return run(r, command, onPath) })
}

// command runs a program in dir, without a shell; a failed run returns its stderr.
func command(dir, name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	c.Dir = dir
	out, err := c.Output()
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		msg := strings.TrimSpace(string(ee.Stderr))
		if msg == "" {
			msg = strings.TrimSpace(string(out))
		}
		if strings.Contains(msg, "No module named pip") {
			return "", fmt.Errorf("pip is not installed for %s: install pip (python3-pip) on the agent's machine", name)
		}
		if strings.Contains(msg, "externally-managed-environment") {
			return "", fmt.Errorf("%s: the system's Python is managed by the OS package manager (PEP 668) and pip may not change it: set the input virtualenv, or breakSystemPackages to change it anyway", name)
		}
		if len(msg) > 2000 {
			msg = "..." + msg[len(msg)-2000:]
		}
		return "", fmt.Errorf("%s %s: exit code %d: %s", name, strings.Join(args, " "), ee.ExitCode(), msg)
	case err != nil:
		return "", err
	}
	return string(out), nil
}

func onPath(name string) bool { _, err := exec.LookPath(name); return err == nil }
