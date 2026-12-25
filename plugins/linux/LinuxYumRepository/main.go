// SPDX-License-Identifier: Apache-2.0

// LinuxYumRepository keeps one repository section in a dnf or yum .repo file on the agent's machine, or removes it.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
