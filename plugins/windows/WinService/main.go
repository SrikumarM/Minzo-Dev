// SPDX-License-Identifier: Apache-2.0

// WinService creates, configures, starts, stops, pauses or deletes a Windows service on the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open, create) })
}
