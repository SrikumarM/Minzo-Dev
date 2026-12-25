// SPDX-License-Identifier: Apache-2.0

// WinCopy copies a file, a folder or given text to a path on the agent's Windows machine.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
