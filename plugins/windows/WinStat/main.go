// SPDX-License-Identifier: Apache-2.0

// WinStat reads facts about a path on the agent's Windows machine and sets them as output variables; it changes nothing.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, winSystem{}) })
}
