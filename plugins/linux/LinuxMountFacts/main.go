// SPDX-License-Identifier: Apache-2.0

// LinuxMountFacts reads the mounted and configured file systems of the agent's machine and changes nothing.
// The result has mountPoints, a map of each mount point to its first entry, and aggregateMounts, the later
// entries of a mount point mounted more than once, when asked for.
package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"minzo.dev/plugins/internal/infoout"
)

func main() { infoout.Main(run) }

// mountList runs the mount program with no arguments, which prints what is mounted.
var mountList = func(bin string, timeout time.Duration) (string, error) {
	ctx := context.Background()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	out, err := exec.CommandContext(ctx, bin).Output()
	var ee *exec.ExitError
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		return "", errTimeout
	case errors.As(err, &ee):
		return "", fmt.Errorf("%s exited with code %d: %s", bin, ee.ExitCode(), strings.TrimSpace(string(ee.Stderr)))
	}
	return string(out), err
}

var errTimeout = errors.New("timed out")
