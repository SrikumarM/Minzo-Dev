// SPDX-License-Identifier: Apache-2.0

// WinDsc brings one PowerShell Desired State Configuration resource to the given settings with
// Invoke-DscResource on the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
