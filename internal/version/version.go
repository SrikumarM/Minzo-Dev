// SPDX-License-Identifier: Apache-2.0

// Package version holds the build version and the command handling the binaries share until
// their real commands arrive in later milestones.
package version

import (
	"fmt"
	"io"
)

// Version is stamped at link time:
// -ldflags "-X github.com/batikair/pipelines/internal/version.Version=1.2.3".
var Version = "dev"

// Run handles the command line of a binary named prog and returns its exit code.
func Run(prog string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "version" {
		fmt.Fprintf(stdout, "%s %s\n", prog, Version)
		return 0
	}
	fmt.Fprintf(stderr, "usage: %s version\n", prog)
	return 2
}
