// SPDX-License-Identifier: Apache-2.0

// LinuxDpkgSelections sets the dpkg selection of a package on the agent's machine, such as hold.
package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"

	"minzo.dev/plugins/internal/task"
)

func main() {
	s := &system{
		isRoot: os.Geteuid() == 0,
		has:    func(name string) bool { _, err := exec.LookPath(name); return err == nil },
		run:    command,
	}
	task.Main(func(r *task.Run) error { return run(r, s) })
}

// command runs a program with no shell and C messages, so they parse on any locale. A program that exits
// with a code other than 0 is not an error here: the caller reads the code.
func command(stdin, name string, args ...string) (result, error) {
	c := exec.Command(name, args...)
	c.Env = append(os.Environ(), "LC_ALL=C")
	if stdin != "" {
		c.Stdin = strings.NewReader(stdin)
	}
	var out, errOut bytes.Buffer
	c.Stdout, c.Stderr = &out, &errOut
	err := c.Run()
	res := result{out: out.String(), errOut: errOut.String()}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		res.code = ee.ExitCode()
		return res, nil
	}
	return res, err
}
