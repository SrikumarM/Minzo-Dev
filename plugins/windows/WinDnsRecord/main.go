// SPDX-License-Identifier: Apache-2.0

// WinDnsRecord keeps the records of one name and type in a zone of the DNS Server on the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
