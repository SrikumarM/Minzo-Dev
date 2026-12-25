// SPDX-License-Identifier: Apache-2.0

// WinDiskInfo lists the disks of the agent's Windows machine with their partitions, volumes and backing
// devices; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(newMachine()) })
}
