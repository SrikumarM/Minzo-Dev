// SPDX-License-Identifier: Apache-2.0

// WinFeatureInfo lists the Windows features of the agent's machine and whether each is installed; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(newSystem()) })
}
