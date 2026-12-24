// SPDX-License-Identifier: Apache-2.0

// LinuxCron keeps one named cron job or variable in a user's crontab, or in a file under /etc/cron.d.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strings"

	"minzo.dev/plugins/internal/task"
)

func main() {
	s := system{crontab: crontab, root: "/", euid: os.Geteuid()}
	if u, err := user.Current(); err == nil {
		s.self = u.Username
	}
	task.Main(func(r *task.Run) error { return run(r, s) })
}

// crontab runs the real crontab with stdin; a failed command returns its stderr, never its stdin, as the error.
func crontab(stdin string, args ...string) (string, error) {
	c := exec.Command("crontab", args...)
	c.Stdin = strings.NewReader(stdin)
	out, err := c.Output()
	var ee *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return "", errors.New("crontab is not on PATH: LinuxCron needs cron (the cron package on Debian and Ubuntu, cronie on Fedora and RHEL)")
	case errors.As(err, &ee):
		return "", fmt.Errorf("crontab %s: %s", strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
	}
	return string(out), err
}
