// SPDX-License-Identifier: Apache-2.0

// WinUserRight grants or revokes a user right in the local security policy of the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
