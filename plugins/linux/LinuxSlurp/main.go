// SPDX-License-Identifier: Apache-2.0

// LinuxSlurp reads a small file on the agent's machine into an output variable as base64 and changes nothing.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
