// SPDX-License-Identifier: Apache-2.0

// WinCommand runs one program on the agent's Windows machine, with no shell: the command line is
// passed as written, or built from an argument list with Windows quoting.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
