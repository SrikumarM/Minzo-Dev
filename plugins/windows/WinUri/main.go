// SPDX-License-Identifier: Apache-2.0

// WinUri sends an HTTP or HTTPS request from the agent's machine and sets its status and answer as outputs.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
