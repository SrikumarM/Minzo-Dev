// SPDX-License-Identifier: Apache-2.0

// WinAuditRule keeps or removes one account's audit entry in the system access list (SACL) of a file,
// folder or registry key on the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
