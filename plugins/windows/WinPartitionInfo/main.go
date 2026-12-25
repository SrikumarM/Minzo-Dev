// SPDX-License-Identifier: Apache-2.0

// WinPartitionInfo lists the partitions of the agent's Windows machine; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(newMachine()) })
}
