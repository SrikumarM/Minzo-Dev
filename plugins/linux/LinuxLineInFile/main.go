// SPDX-License-Identifier: Apache-2.0

// LinuxLineInFile makes sure a line is in a text file on the agent's machine, or is not.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
