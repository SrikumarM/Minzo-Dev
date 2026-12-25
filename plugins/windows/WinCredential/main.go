// SPDX-License-Identifier: Apache-2.0

// WinCredential creates, changes or removes one Credential Manager entry of the account the agent runs as.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
