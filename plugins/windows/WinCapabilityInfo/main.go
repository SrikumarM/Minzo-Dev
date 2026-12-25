// SPDX-License-Identifier: Apache-2.0

// WinCapabilityInfo lists the Windows capabilities (features on demand) of the agent's machine and their state; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(newSystem()) })
}
