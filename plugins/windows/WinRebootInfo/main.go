// SPDX-License-Identifier: Apache-2.0

// WinRebootInfo reads whether the agent's Windows machine waits for a restart; it changes nothing and never restarts.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(winReader{}) })
}
