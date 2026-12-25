// SPDX-License-Identifier: Apache-2.0

// LinuxTimezone sets the time zone of the agent's machine, and whether its hardware clock keeps UTC or local time.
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
	// systemd runs when this folder exists; timedatectl alone is not enough, it needs timedated on D-Bus.
	fi, err := os.Stat("/run/systemd/system")
	systemd := err == nil && fi.IsDir()
	task.Main(func(r *task.Run) error { return run(r, "/", os.Geteuid(), systemd, timedatectl) })
}

var errNoTimedatectl = errors.New("timedatectl is not on PATH: systemd runs on this machine, but its timedatectl tool is missing")

// hasTimedatectl tells whether timedatectl is on PATH; tests replace it.
var hasTimedatectl = func() bool { _, err := exec.LookPath("timedatectl"); return err == nil }

// timedatectl runs the real timedatectl; a failed command returns its stderr as the error.
func timedatectl(args ...string) (string, error) {
	out, err := exec.Command("timedatectl", args...).Output()
	var ee *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return "", errNoTimedatectl
	case errors.As(err, &ee):
		return "", fmt.Errorf("timedatectl %s: %s", strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
	}
	return string(out), err
}
