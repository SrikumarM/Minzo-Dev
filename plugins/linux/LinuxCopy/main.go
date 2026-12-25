// SPDX-License-Identifier: Apache-2.0

// LinuxCopy copies a file or folder, or given text, to a path on the agent's machine, with the wanted
// owner, group, mode, attributes and SELinux context. Files already holding the same content are left.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
