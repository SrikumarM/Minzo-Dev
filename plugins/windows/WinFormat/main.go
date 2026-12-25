// SPDX-License-Identifier: Apache-2.0

// WinFormat formats a volume of the agent's machine when it does not have the file system asked for.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
