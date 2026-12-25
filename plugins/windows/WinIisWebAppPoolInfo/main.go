// SPDX-License-Identifier: Apache-2.0

// WinIisWebAppPoolInfo lists the IIS application pools of the agent's machine with their settings; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(open()) })
}
