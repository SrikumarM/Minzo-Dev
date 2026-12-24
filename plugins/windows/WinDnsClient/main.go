// SPDX-License-Identifier: Apache-2.0

// WinDnsClient sets the DNS servers of network adapters on the agent's machine, or resets them to DHCP.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
