// SPDX-License-Identifier: Apache-2.0

// WinRegion sets the home location, regional format and system locale, and copies them to other profiles.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
