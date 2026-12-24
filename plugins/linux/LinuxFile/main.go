// SPDX-License-Identifier: Apache-2.0

// LinuxFile makes sure a path on the agent's machine is a file, folder or link, or is gone,
// with the wanted owner, group and mode.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
