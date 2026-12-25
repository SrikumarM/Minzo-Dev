// SPDX-License-Identifier: Apache-2.0

// WinAutoLogon turns automatic logon of one account on, with its password kept as an LSA secret, or off.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
