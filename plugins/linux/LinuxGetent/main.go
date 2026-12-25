// SPDX-License-Identifier: Apache-2.0

// LinuxGetent looks up entries of a name service database with getent and changes nothing.
// The result is a map of each entry's first field to the list of its records, each a list of the other fields.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"

	"minzo.dev/plugins/internal/infoout"
)

func main() { infoout.Main(func() error { return run(getent) }) }

// getent runs the real getent; err is set only when it could not run or was killed.
func getent(args ...string) (stdout, stderr string, rc int, err error) {
	cmd := exec.Command("getent", args...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	var ee *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return "", "", -1, errors.New("getent is not on PATH: install it (glibc's libc-bin, or musl-utils on Alpine)")
	case errors.As(err, &ee) && ee.ExitCode() >= 0:
		return out.String(), errOut.String(), ee.ExitCode(), nil
	case err != nil:
		return "", "", -1, fmt.Errorf("run getent: %w", err)
	}
	return out.String(), errOut.String(), 0, nil
}
