// SPDX-License-Identifier: Apache-2.0

// LinuxSystemd brings a systemd unit of the system, user or global manager to the wanted state,
// start-at-boot and mask settings, and reports the unit's properties.
package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"

	"minzo.dev/plugins/internal/task"
)

func main() {
	s := &system{run: systemctl, isRoot: os.Geteuid() == 0}
	task.Main(func(r *task.Run) error { return run(r, s) })
}

// systemctl runs the real systemctl with C messages, so its output reads the same on any locale.
func systemctl(args ...string) (result, error) {
	c := exec.Command("systemctl", args...)
	c.Env = append(os.Environ(), "LC_ALL=C", "SYSTEMD_PAGER=", "SYSTEMD_COLORS=0")
	var out, errOut bytes.Buffer
	c.Stdout, c.Stderr = &out, &errOut
	err := c.Run()
	var ee *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return result{}, errors.New("systemctl is not on PATH: LinuxSystemd needs a machine that runs systemd")
	case errors.As(err, &ee):
		return result{Out: out.String(), Err: errOut.String(), Code: ee.ExitCode()}, nil
	case err != nil:
		return result{}, err
	}
	return result{Out: out.String(), Err: errOut.String()}, nil
}
