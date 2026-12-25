// SPDX-License-Identifier: Apache-2.0

// WinAuditPolicySystem sets the system audit policy of one category or subcategory on the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
