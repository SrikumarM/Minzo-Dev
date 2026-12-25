// SPDX-License-Identifier: Apache-2.0

// LinuxReboot asks the agent to restart its machine once the job has ended, with the task.restart
// logging command; the agent checks that it may and does the restart (docs/agents.md).
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
