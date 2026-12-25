// SPDX-License-Identifier: Apache-2.0

// WinIisWebsite creates, changes, starts, stops, restarts or removes an IIS website and its bindings.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
