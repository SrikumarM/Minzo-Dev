// SPDX-License-Identifier: Apache-2.0

// WinIisVirtualDirectory creates, changes or removes a virtual directory in an IIS site or application of the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
