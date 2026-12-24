// SPDX-License-Identifier: Apache-2.0

// LinuxLocale generates or removes a locale on the agent's machine and can make it the default LANG.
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
	task.Main(func(r *task.Run) error {
		return run(r, sys{root: "/", admin: os.Geteuid() == 0, has: onPath, run: command})
	})
}

// command runs a program without a shell; a failed command returns its output as the error.
func command(name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	var stderr strings.Builder
	c.Stderr = &stderr
	out, err := c.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(string(out))
		}
		if len(msg) > 2000 {
			msg = "..." + msg[len(msg)-2000:]
		}
		return string(out), fmt.Errorf("%s %s: exit code %d: %s", name, strings.Join(args, " "), ee.ExitCode(), msg)
	}
	return string(out), err
}

func onPath(name string) bool { _, err := exec.LookPath(name); return err == nil }
