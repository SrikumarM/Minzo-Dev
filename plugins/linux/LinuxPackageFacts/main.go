// SPDX-License-Identifier: Apache-2.0

// LinuxPackageFacts lists the installed packages of the agent's machine and changes nothing.
// The result maps each package name to a list of its installed copies (several versions or architectures).
package main

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"minzo.dev/plugins/internal/infoout"
)

func main() { infoout.Main(run) }

// command runs a package manager's query program and returns its output; tests replace it.
var command = func(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return "", fmt.Errorf("%s exited with code %d: %s", name, ee.ExitCode(), strings.TrimSpace(errOut.String()))
	}
	return string(out), err
}

// lookPath tells whether a program is on PATH; tests replace it.
var lookPath = func(name string) bool { _, err := exec.LookPath(name); return err == nil }
