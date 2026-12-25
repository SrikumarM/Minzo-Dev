// SPDX-License-Identifier: Apache-2.0

// WinIisWebsiteInfo lists the IIS websites of the agent's machine with their bindings; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(open()) })
}
