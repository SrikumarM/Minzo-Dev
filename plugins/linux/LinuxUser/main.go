// SPDX-License-Identifier: Apache-2.0

// LinuxUser brings a local user account on the agent's machine to the wanted state and settings.
package main

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error { return run(r, "/", command) })
}

// command runs a real program with stdin; a failed command returns its output, never its stdin, as the error.
func command(stdin, name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Stdin = strings.NewReader(stdin)
	out, err := c.CombinedOutput()
	var ee *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return fmt.Errorf("%s is not on PATH: LinuxUser needs the shadow tools useradd, usermod, userdel and chpasswd (the passwd package on Debian, shadow on Alpine)", name)
	case errors.As(err, &ee):
		return fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return err
}
