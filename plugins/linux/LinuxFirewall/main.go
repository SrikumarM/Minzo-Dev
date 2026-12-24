// SPDX-License-Identifier: Apache-2.0

// LinuxFirewall opens or closes a port or a service in firewalld or ufw on the agent's machine.
package main

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error { return run(r, sys{root: "/", has: onPath, run: command}) })
}

// command runs a program without a terminal; a non-zero exit returns its code and its stderr as the error.
func command(name string, args ...string) (string, int, error) {
	c := exec.Command(name, args...)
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
