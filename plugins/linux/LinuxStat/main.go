// SPDX-License-Identifier: Apache-2.0

// LinuxStat reads facts about a path on the agent's machine into output variables and changes nothing.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
