// SPDX-License-Identifier: Apache-2.0

// WinInitializeDiskInfo lists the disks of the agent's Windows machine and whether each is initialized; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(newMachine()) })
}
