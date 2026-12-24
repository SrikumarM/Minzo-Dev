// SPDX-License-Identifier: Apache-2.0

// LinuxWaitFor waits until a TCP port or a file on the agent's machine is in the wanted state, or fails at the timeout.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	// Waiting changes nothing, so the changed output is always false.
	task.Main(func(r *task.Run) error { return run(r.CheckOnly) })
}
