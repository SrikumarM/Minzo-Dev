// SPDX-License-Identifier: Apache-2.0

// WinFormatInfo lists the volumes of the agent's Windows machine and how they are formatted; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(newMachine()) })
}
