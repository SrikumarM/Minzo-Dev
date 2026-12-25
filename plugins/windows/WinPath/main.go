// SPDX-License-Identifier: Apache-2.0

// WinPath adds folders to, or removes them from, a lasting path-like environment variable such as PATH.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, task.Input, open, broadcast) })
}
