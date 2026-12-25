// SPDX-License-Identifier: Apache-2.0

// WinScheduledTaskInfo lists the tasks of a Task Scheduler folder on the agent's Windows machine, and reads one
// task's actions, triggers, account, settings and state; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(newSystem()) })
}
