// SPDX-License-Identifier: Apache-2.0

// WinWhoami reads the account the agent runs as, from its process token; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(winReader{}) })
}
