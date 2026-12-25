// SPDX-License-Identifier: Apache-2.0

// WinIisPageOrder sets the ordered list of default documents of an IIS website or application.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
