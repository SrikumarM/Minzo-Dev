// SPDX-License-Identifier: Apache-2.0

// WinHostname renames the agent's machine; the new name takes effect at the next restart.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
