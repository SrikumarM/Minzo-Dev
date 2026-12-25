// SPDX-License-Identifier: Apache-2.0

// WinHttpProxy sets the machine-wide WinHTTP proxy, or turns it off for direct access.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
