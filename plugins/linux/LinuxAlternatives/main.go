// SPDX-License-Identifier: Apache-2.0

// LinuxAlternatives picks the default program of an alternatives group on the agent's machine.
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
	s := &system{root: "/", isRoot: os.Geteuid() == 0}
	// RHEL ships alternatives (update-alternatives there is a link to it); Debian and SUSE only update-alternatives.
	if p, err := exec.LookPath("alternatives"); err == nil {
		s.tool, s.rhel = p, true
	} else if p, err := exec.LookPath("update-alternatives"); err == nil {
		s.tool = p
	}
	s.run = func(args ...string) (string, error) { return command(s.tool, args...) }
	task.Main(func(r *task.Run) error { return run(r, s) })
}

// command runs the tool with C messages, so its output parses on any locale; a failure returns its stderr.
func command(tool string, args ...string) (string, error) {
	c := exec.Command(tool, args...)
	c.Env = append(os.Environ(), "LC_ALL=C")
	out, err := c.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return "", fmt.Errorf("%s %s: %s", tool, strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
	}
	return string(out), err
}
