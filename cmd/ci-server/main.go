// SPDX-License-Identifier: Apache-2.0

// Command ci-server is the control server: API, scheduler, git mirror and web UI.
package main

import (
	"os"

	"github.com/batikair/pipelines/internal/version"
)

func main() {
	os.Exit(version.Run("ci-server", os.Args[1:], os.Stdout, os.Stderr))
}
