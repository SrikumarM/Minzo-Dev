// SPDX-License-Identifier: Apache-2.0

// LinuxUnarchive extracts a zip, tar, gzip, bzip2, xz or zstd archive into a folder on the agent's machine,
// writing only the entries that differ from what is there, and never outside that folder.
package main

import "minzo.dev/plugins/internal/task"

func main() { task.Main(run) }
