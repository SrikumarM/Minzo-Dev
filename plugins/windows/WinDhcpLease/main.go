// SPDX-License-Identifier: Apache-2.0

// WinDhcpLease keeps an IPv4 lease or reservation of the DHCP Server on the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
