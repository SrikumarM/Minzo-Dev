// SPDX-License-Identifier: Apache-2.0

// LinuxExpect runs a command on a pseudo-terminal and types the answers to the prompts it shows.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
