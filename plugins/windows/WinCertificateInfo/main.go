// SPDX-License-Identifier: Apache-2.0

// WinCertificateInfo lists the certificates of a certificate store on the agent's Windows machine; it changes nothing.
package main

import "minzo.dev/plugins/internal/infoout"

func main() {
	infoout.Main(func() error { return run(newSystem()) })
}
