// SPDX-License-Identifier: Apache-2.0

// Command ci-agent runs pipeline jobs on build machines and deployment targets.
package main

import (
	"os"

	"github.com/batikair/pipelines/internal/version"
)

func main() {
	os.Exit(version.Run("ci-agent", os.Args[1:], os.Stdout, os.Stderr))
}
