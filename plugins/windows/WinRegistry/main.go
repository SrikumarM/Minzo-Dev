// SPDX-License-Identifier: Apache-2.0

// WinRegistry brings a registry key or value on the agent's machine to the wanted state.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
