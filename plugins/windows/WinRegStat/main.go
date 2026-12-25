// SPDX-License-Identifier: Apache-2.0

// WinRegStat reads a registry key or value on the agent's Windows machine into a JSON result; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(winReader{}) })
}
