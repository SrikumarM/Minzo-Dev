// SPDX-License-Identifier: Apache-2.0

// WinFileCompression turns NTFS compression on or off for a file or folder on the agent's machine, and
// with recurse for everything inside the folder.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
