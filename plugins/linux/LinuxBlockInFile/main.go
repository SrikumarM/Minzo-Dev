// SPDX-License-Identifier: Apache-2.0

// LinuxBlockInFile keeps one block of lines between two marker lines in a text file on the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
