// SPDX-License-Identifier: Apache-2.0

// WinIisAuthentication turns one IIS authentication method on or off for a website or application.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
