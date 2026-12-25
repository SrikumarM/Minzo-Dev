// SPDX-License-Identifier: Apache-2.0

// WinProductFacts reads the Windows product id, license state and BIOS facts of the agent's machine; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(winSystem{}) })
}
