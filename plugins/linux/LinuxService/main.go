// SPDX-License-Identifier: Apache-2.0

// LinuxService brings a systemd unit on the agent's machine to the wanted state and start setting.
package main

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error { return run(r, systemctl) })
}

// systemctl runs the real systemctl; a failed command returns its stderr as the error.
func systemctl(args ...string) (string, error) {
	out, err := exec.Command("systemctl", args...).Output()
	var ee *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return "", errors.New("systemctl is not on PATH: LinuxService needs a machine that runs systemd")
	case errors.As(err, &ee):
		return "", fmt.Errorf("systemctl %s: %s", strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
	}
	return string(out), err
}
