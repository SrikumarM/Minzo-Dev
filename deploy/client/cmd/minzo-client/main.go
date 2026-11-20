// SPDX-License-Identifier: Apache-2.0

// Command minzo-client is the AgentHall agent: it runs pipeline jobs on build machines and deployment targets.
package main

import (
	"os"

	"minzo.dev/minzo/internal/agent/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr, os.Getenv))
}
