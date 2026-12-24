// SPDX-License-Identifier: Apache-2.0

// WinHosts keeps a host name's entry in the hosts file of the agent's Windows machine.
package main

import (
	"os"
	"path/filepath"

	"minzo.dev/plugins/internal/task"
)

func main() {
	def := ""
	if root := os.Getenv("SystemRoot"); root != "" {
		def = filepath.Join(root, "System32", "drivers", "etc", "hosts")
	}
	task.Main(func(r *task.Run) error { return run(r, winAttrs{}, envInput, def) })
}

// envInput is an input as the agent passes it, INPUT_<NAME>.
func envInput(name string) string { return os.Getenv("INPUT_" + task.EnvName(name)) }
