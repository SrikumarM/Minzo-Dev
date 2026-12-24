// SPDX-License-Identifier: Apache-2.0

// LinuxReplace replaces every match of a regular expression in a text file on the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
