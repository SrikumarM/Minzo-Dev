// SPDX-License-Identifier: Apache-2.0

// WinRoute adds a static IPv4 route that Windows keeps across restarts, or removes it.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
