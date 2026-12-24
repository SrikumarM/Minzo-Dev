// SPDX-License-Identifier: Apache-2.0

// WinGroup brings a local group on the agent's machine, and its members, to the wanted state.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
