// SPDX-License-Identifier: Apache-2.0

// WinIisWebApplicationInfo lists the web applications of the IIS sites of the agent's machine; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(open()) })
}
