// SPDX-License-Identifier: Apache-2.0

package service

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

var errCannotRestart = errors.New("restarting the machine needs the agent installed as a systemd service running as root")

// CanRestart says why this agent cannot restart its machine, nil when it can: it must run as a
// systemd service (systemd starts it and sets INVOCATION_ID) and as root.
func CanRestart() error { return canRestart(os.Getenv, os.Getppid, os.Geteuid) }

func canRestart(getenv func(string) string, ppid, euid func() int) error {
	if getenv("INVOCATION_ID") == "" || ppid() != 1 || euid() != 0 {
		return errCannotRestart
	}
	return nil
}

// restartTools are the commands that restart the machine, in the order tried, each from the
// first folder that holds it; never through a shell or PATH.
var restartTools = []struct {
	paths []string
	args  []string
}{
	{[]string{"/usr/bin/systemctl", "/bin/systemctl"}, []string{"reboot"}},
	{[]string{"/usr/sbin/shutdown", "/sbin/shutdown"}, []string{"-r", "now"}},
}

// RestartMachine asks systemd to restart the machine, or shutdown when that fails. It returns
// once the restart is under way; the agent's own log has msg already.
func RestartMachine(string) error {
	return restartWith(func(p string) bool { _, err := os.Stat(p); return err == nil }, func(name string, args ...string) error {
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	})
}

func restartWith(exists func(string) bool, run func(name string, args ...string) error) error {
	var errs []error
	for _, t := range restartTools {
		for _, p := range t.paths {
			if !exists(p) {
				continue
			}
			err := run(p, t.args...)
			if err == nil {
				return nil
			}
			errs = append(errs, fmt.Errorf("%s %s: %w", p, strings.Join(t.args, " "), err))
			break
		}
	}
	if len(errs) == 0 {
		return errors.New("neither systemctl nor shutdown is in /usr/bin, /bin, /usr/sbin or /sbin")
	}
	return errors.Join(errs...)
}
