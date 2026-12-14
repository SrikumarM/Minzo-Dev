// SPDX-License-Identifier: Apache-2.0

package product

import "testing"

func TestOf(t *testing.T) {
	for in, want := range map[string]string{
		"/opt/minzo/minzo-client": "minzo", "/opt/batik-air/batik-air-client.exe": "batik-air",
		"BATIKAIR-CLIENT.EXE": "batikair", "minzo-client-linux-amd64": "minzo", "acme-client-windows-amd64.exe": "acme",
		"product.test": "minzo", "client": "minzo", "-client": "minzo", "1abc-client": "minzo", "abc--client": "minzo",
		"a-very-long-product-name-client": "minzo", "minzo-clientx": "minzo", "": "minzo",
	} {
		if got := Of(in); got != want {
			t.Errorf("Of(%q) = %q, want %q", in, got, want)
		}
	}
}
