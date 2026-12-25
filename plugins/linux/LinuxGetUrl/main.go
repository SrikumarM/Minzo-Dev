// SPDX-License-Identifier: Apache-2.0

// LinuxGetUrl downloads a file over HTTP or HTTPS to the agent's machine, only when it is missing or different.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
