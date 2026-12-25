// SPDX-License-Identifier: Apache-2.0

// WinDsc3 tests a DSC version 3 configuration document with the dsc command and sets it only when a
// resource is not in its desired state.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
