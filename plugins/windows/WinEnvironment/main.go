// SPDX-License-Identifier: Apache-2.0

// WinEnvironment brings a lasting environment variable on the agent's machine to the wanted value.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open, broadcast) })
}
