// SPDX-License-Identifier: Apache-2.0

// WinIisWebApplication creates, changes or removes a web application in an IIS site of the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
