// SPDX-License-Identifier: Apache-2.0

// WinFind lists the entries under folders on the agent's Windows machine that match its rules; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(newWinSystem()) })
}
