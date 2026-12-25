// SPDX-License-Identifier: Apache-2.0

// WinDnsZone creates, changes or removes a zone on the DNS Server of the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
