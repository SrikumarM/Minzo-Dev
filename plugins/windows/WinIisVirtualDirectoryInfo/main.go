// SPDX-License-Identifier: Apache-2.0

// WinIisVirtualDirectoryInfo lists the virtual directories of the IIS sites of the agent's machine; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(open()) })
}
