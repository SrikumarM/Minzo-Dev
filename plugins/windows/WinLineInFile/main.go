// SPDX-License-Identifier: Apache-2.0

// WinLineInFile makes sure a line is in a text file on the agent's Windows machine, or is not.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, winAttrs{}) })
}
