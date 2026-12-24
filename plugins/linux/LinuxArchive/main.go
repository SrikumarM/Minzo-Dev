// SPDX-License-Identifier: Apache-2.0

// LinuxArchive makes a tar, gzip-compressed tar or zip archive of files and folders on the agent's
// machine, and writes it again only when its content would differ.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
