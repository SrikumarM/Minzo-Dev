// SPDX-License-Identifier: Apache-2.0

// WinPackage installs or removes an MSI or EXE package on the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open(), download) })
}
