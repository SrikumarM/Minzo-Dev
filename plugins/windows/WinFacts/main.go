// SPDX-License-Identifier: Apache-2.0

// WinFacts gathers facts about the agent's Windows machine into a JSON result and changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(winHost{}) })
}
