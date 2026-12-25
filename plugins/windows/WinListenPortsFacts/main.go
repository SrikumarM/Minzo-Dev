// SPDX-License-Identifier: Apache-2.0

// WinListenPortsFacts lists the open TCP and UDP ports of the agent's Windows machine and their processes; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(newWinSystem()) })
}
