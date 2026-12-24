// SPDX-License-Identifier: Apache-2.0

// WinTimezone sets the time zone of the agent's Windows machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error {
		c, err := open()
		if err != nil {
			return err
		}
		return run(r, c)
	})
}
