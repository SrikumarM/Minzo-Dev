// SPDX-License-Identifier: Apache-2.0

// LinuxSelinux sets the SELinux mode, policy and booleans on the agent's machine.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error { return run(r, command, os.Geteuid() == 0) })
}

// command runs a real program; a missing one keeps exec.ErrNotFound, a failed one returns its stderr.
func command(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).Output()
	var ee *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return "", fmt.Errorf("%s is not on PATH: %w", name, exec.ErrNotFound)
	case errors.As(err, &ee):
		return "", fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
	}
	return string(out), err
}
