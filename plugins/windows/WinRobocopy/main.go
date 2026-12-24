// SPDX-License-Identifier: Apache-2.0

// WinRobocopy copies or mirrors a folder on the agent's machine with robocopy.exe.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
