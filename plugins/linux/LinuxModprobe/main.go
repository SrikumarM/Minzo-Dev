// SPDX-License-Identifier: Apache-2.0

// LinuxModprobe loads or unloads a kernel module on the agent's machine and keeps its boot files.
package main

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error { return run(r, "/", modprobe) })
}

// modprobe runs the real modprobe; a failed command returns its output as the error.
func modprobe(args ...string) error {
	out, err := exec.Command("modprobe", args...).CombinedOutput()
	var ee *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return errors.New("modprobe is not on PATH: LinuxModprobe needs kmod (the kmod package)")
	case errors.As(err, &ee):
		return fmt.Errorf("modprobe %s: %s", strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return err
}
