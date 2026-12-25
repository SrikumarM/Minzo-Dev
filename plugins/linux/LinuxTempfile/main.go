// SPDX-License-Identifier: Apache-2.0

// LinuxTempfile creates a new temporary file or folder on the agent's machine and sets its path as an output.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
