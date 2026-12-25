// SPDX-License-Identifier: Apache-2.0

// WinOwner makes one account the owner of a file or folder on the agent's machine, and with recurse of
// everything inside the folder.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
