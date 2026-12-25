// SPDX-License-Identifier: Apache-2.0

// WinFirewall sets the state and default actions of the Windows firewall profiles on the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
