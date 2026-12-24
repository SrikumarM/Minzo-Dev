// SPDX-License-Identifier: Apache-2.0

// LinuxPackage installs, removes or upgrades packages on the agent's machine with its package manager.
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
	task.Main(func(r *task.Run) error { return run(r, command, onPath) })
}

// command runs a program without a terminal; a non-zero exit returns its code and its stderr as the error.
func command(name string, args ...string) (string, int, error) {
	c := exec.Command(name, args...)
	c.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	out, err := c.Output()
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		msg := strings.TrimSpace(string(ee.Stderr))
		if msg == "" {
			msg = strings.TrimSpace(string(out))
		}
		if len(msg) > 2000 {
			msg = "..." + msg[len(msg)-2000:]
		}
		return string(out), ee.ExitCode(), fmt.Errorf("%s %s: exit code %d: %s", name, strings.Join(args, " "), ee.ExitCode(), msg)
	case err != nil:
		return "", -1, err
	}
	return string(out), 0, nil
}

func onPath(name string) bool { _, err := exec.LookPath(name); return err == nil }
