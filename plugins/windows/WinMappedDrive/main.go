// SPDX-License-Identifier: Apache-2.0

// WinMappedDrive maps a drive letter to a network share for the agent's account, or removes the mapping.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
