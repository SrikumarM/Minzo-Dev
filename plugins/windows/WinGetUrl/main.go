// SPDX-License-Identifier: Apache-2.0

// WinGetUrl downloads a file over HTTP or HTTPS to the agent's machine, replacing it only when its content differs.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
