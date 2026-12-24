// SPDX-License-Identifier: Apache-2.0

// LinuxSnap installs, removes or refreshes snap packages on the agent's machine.
package main

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error { return run(r, snap) })
}

// snap runs the real snap command; a failed command returns its stderr as the error.
func snap(args ...string) (string, error) {
	out, err := exec.Command("snap", args...).Output()
	var ee *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return "", errNoSnap
	case errors.As(err, &ee):
		msg := strings.TrimSpace(string(ee.Stderr))
		if msg == "" {
			msg = strings.TrimSpace(string(out))
		}
		if len(msg) > 2000 {
			msg = "..." + msg[len(msg)-2000:]
		}
		return string(out), fmt.Errorf("snap %s: %s", strings.Join(args, " "), msg)
	}
	return string(out), err
}
