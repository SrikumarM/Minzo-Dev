// SPDX-License-Identifier: Apache-2.0

// LinuxFetch copies a file on the agent's machine into the job's artifact staging folder.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
