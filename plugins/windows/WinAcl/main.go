// SPDX-License-Identifier: Apache-2.0

// WinAcl brings one explicit access entry, the owner and the inheritance of a file or folder on the
// agent's machine to the wanted state.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
