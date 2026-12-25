// SPDX-License-Identifier: Apache-2.0

// LinuxTemplate renders a template file with the job's variables and writes the result to a file on the
// agent's machine, only when its content differs.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
