// SPDX-License-Identifier: Apache-2.0

// WinOptionalFeature enables or disables Windows optional features, by their DISM names, on the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
