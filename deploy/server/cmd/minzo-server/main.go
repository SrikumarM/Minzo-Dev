// SPDX-License-Identifier: Apache-2.0

// Command minzo-server is the AgentHall control server: API, scheduler, git mirror and web UI.
package main

import (
	"os"

	"minzo.dev/minzo/internal/server/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr, os.Getenv))
}
