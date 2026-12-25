// SPDX-License-Identifier: Apache-2.0

// LinuxUri sends an HTTP request from the agent's machine and gives the response to later steps.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
