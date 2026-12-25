// SPDX-License-Identifier: Apache-2.0

// WinIisWebAppPool creates, changes, starts, stops, recycles or removes an IIS application pool.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
