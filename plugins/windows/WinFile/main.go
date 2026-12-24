// SPDX-License-Identifier: Apache-2.0

// WinFile makes sure a path on the agent's Windows machine is a file or a folder, or is gone, with the wanted attributes.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, winAttrs{}) })
}
