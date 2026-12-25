// SPDX-License-Identifier: Apache-2.0

// WinServiceInfo lists the services and drivers of the agent's Windows machine with their settings; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(newSystem()) })
}
