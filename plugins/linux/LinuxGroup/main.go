// SPDX-License-Identifier: Apache-2.0

// LinuxGroup brings a local group on the agent's machine to the wanted state and id.
package main

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error { return run(r, "/", command) })
}

// lookPath finds a tool on PATH; tests replace it.
var lookPath = exec.LookPath

// missingTool is the error for a tool that is not on PATH.
func missingTool(name string) error {
	return fmt.Errorf("%s is not on PATH: LinuxGroup needs the shadow tools groupadd, groupmod and groupdel (the passwd package on Debian, shadow on Alpine), or with local the libuser tools lgroupadd, lgroupmod and lgroupdel (the libuser package)", name)
}

// command runs a real program; a failed command returns its output as the error.
func command(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	var ee *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return missingTool(name)
	case errors.As(err, &ee):
		return fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return err
}
