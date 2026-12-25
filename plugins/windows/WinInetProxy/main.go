// SPDX-License-Identifier: Apache-2.0

// WinInetProxy sets the Internet Options proxy of the account the agent runs as.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
