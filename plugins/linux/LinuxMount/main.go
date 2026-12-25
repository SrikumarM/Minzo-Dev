// SPDX-License-Identifier: Apache-2.0

// LinuxMount mounts or unmounts a file system on the agent's machine and keeps its /etc/fstab line.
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
		return run(r, sys{mountinfo: "/proc/self/mountinfo", run: command, euid: os.Geteuid,
			has:    func(name string) bool { _, err := exec.LookPath(name); return err == nil },
			mkdir:  func(p string) error { return os.MkdirAll(p, 0o755) },
			exists: func(p string) bool { _, err := os.Stat(p); return err == nil }})
	})
}

// command runs name with args, never through a shell; a failed command returns its stderr as the error.
func command(name string, args ...string) error {
	_, err := exec.Command(name, args...).Output()
	var ee *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return notOnPath(name)
	case errors.As(err, &ee):
		return fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
	}
	return err
}
