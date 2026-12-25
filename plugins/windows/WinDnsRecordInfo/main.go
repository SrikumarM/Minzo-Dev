// SPDX-License-Identifier: Apache-2.0

// WinDnsRecordInfo lists the records of a zone on the DNS Server role of the agent's Windows machine; it
// changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(newMachine()) })
}
