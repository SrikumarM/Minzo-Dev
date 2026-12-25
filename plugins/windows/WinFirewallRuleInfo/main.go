// SPDX-License-Identifier: Apache-2.0

// WinFirewallRuleInfo lists the rules of the agent's Windows firewall, by name, group, direction or state; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(newSystem()) })
}
