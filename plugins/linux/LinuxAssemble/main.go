// SPDX-License-Identifier: Apache-2.0

// LinuxAssemble joins the fragment files of a folder into one file on the agent's machine, written only
// when the result differs, with the wanted owner, group, mode, attributes and SELinux context.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
