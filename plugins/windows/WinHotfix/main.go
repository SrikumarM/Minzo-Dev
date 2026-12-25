// SPDX-License-Identifier: Apache-2.0

// WinHotfix installs or removes a Windows update (.msu or .cab) on the agent's machine, and never restarts it.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
