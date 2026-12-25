// SPDX-License-Identifier: Apache-2.0

// WinReboot asks the agent to restart its machine once the job has ended, with the task.restart
// logging command; the agent checks that it may and does the restart (docs/agents.md). The task
// makes no Windows call, so it builds and is tested on any system.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
