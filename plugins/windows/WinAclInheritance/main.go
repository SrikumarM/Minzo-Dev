// SPDX-License-Identifier: Apache-2.0

// WinAclInheritance turns on or off whether a file or folder on the agent's machine takes its access
// entries from its parent folder.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
