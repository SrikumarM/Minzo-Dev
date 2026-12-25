// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"strings"
	"testing"
)

// TestWinRMAuth: a winrm connection takes a username and a password, with Negotiate, Kerberos or
// Basic, HTTPS or HTTP and an optional SHA-1 or SHA-256 thumbprint; Basic and a thumbprint only
// over HTTPS, and never together; the winrm fields belong to it alone.
func TestWinRMAuth(t *testing.T) {
	on, off := true, false
	sha1 := strings.Repeat("A1", 20)
	sha256 := strings.Repeat("0F", 32)
	for _, c := range []struct {
		kind string
		a    Auth
		ok   bool
	}{
		{"winrm", Auth{Username: `.\deploy`, Password: "p"}, true},
		{"winrm", Auth{Username: `WEB01\deploy`, Password: "p", Authentication: "Negotiate", UseHTTPS: &on, Thumbprint: sha1}, true},
		{"winrm", Auth{Username: "u", Password: "p", Authentication: "Kerberos", Thumbprint: sha256}, true},
		{"winrm", Auth{Username: "u", Password: "p", Authentication: "Basic"}, true},
		{"winrm", Auth{Username: "u", Password: "p", UseHTTPS: &off}, true},
		{"winrm", Auth{Username: "u", Password: "p", Authentication: "Kerberos", UseHTTPS: &off}, true},
		{"winrm", Auth{Username: "u", Password: "p", Authentication: "Basic", UseHTTPS: &off}, false},
		{"winrm", Auth{Username: "u", Password: "p", UseHTTPS: &off, Thumbprint: sha1}, false},
		{"winrm", Auth{Username: "u", Password: "p", Authentication: "Basic", Thumbprint: sha1}, false},
		{"winrm", Auth{Username: "u", Password: "p", Authentication: "NTLM"}, false},
		{"winrm", Auth{Username: "u", Password: "p", Authentication: "negotiate"}, false},
		{"winrm", Auth{Username: "u", Password: "p", Thumbprint: "A1B2"}, false},
		{"winrm", Auth{Username: "u", Password: "p", Thumbprint: strings.Repeat("a1", 20)}, false}, // the API upper-cases it first
		{"winrm", Auth{Username: "u", Password: "p", Thumbprint: strings.Repeat("G1", 20)}, false},
		{"winrm", Auth{Username: "u"}, false},
		{"winrm", Auth{Password: "p"}, false},
		{"winrm", Auth{Username: "u", Password: "p", Token: "t"}, false},
		{"winrm", Auth{Username: "u", Password: "p", PrivateKey: "k"}, false},
		{"winrm", Auth{Username: "u", Password: "p", KnownHosts: "h k"}, false},
		{"winrm", Auth{Username: "u", Password: "p", Insecure: true}, false},
		{"winrm", Auth{}, false},
		{"ssh", Auth{Username: "u", Password: "p", Thumbprint: sha1}, false},
		{"registry", Auth{Username: "u", Password: "p", UseHTTPS: &on}, false},
		{"generic", Auth{Username: "u", Password: "p", Authentication: "Basic"}, false},
		{"generic", Auth{Token: "t", Thumbprint: sha1}, false},
		{"kubernetes", Auth{Token: "t", Thumbprint: sha1}, false},
		{"generic-git", Auth{UseHTTPS: &off}, false},
	} {
		if err := CheckAuth(c.kind, c.a); (err == nil) != c.ok {
			t.Errorf("%s %+v: %v, want ok %v", c.kind, c.a, err, c.ok)
		}
	}
}

// TestCheckWinRMURL: a winrm connection's URL is winrm://host or winrm://host:port and nothing more.
func TestCheckWinRMURL(t *testing.T) {
	for _, u := range []string{"winrm://web1.example", "winrm://web1.example:5986", "winrm://10.0.0.5:5985", "winrm://[fd00::5]:5986"} {
		if _, err := CheckWinRMURL(u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range []string{"", "web1.example", "https://web1.example:5986", "ssh://web1.example", "winrm://", "winrm://u@web1.example",
		"winrm://web1.example/wsman", "winrm://web1.example:0", "winrm://web1.example:65536", "winrm://web1.example?a=b", "winrm://-x"} {
		if _, err := CheckWinRMURL(u); err == nil {
			t.Errorf("%s accepted", u)
		}
	}
}

// TestCleanThumbprint: a thumbprint pasted from the Windows certificate dialog loses its spaces,
// colons and invisible direction mark, and is upper-cased.
func TestCleanThumbprint(t *testing.T) {
	if got := CleanThumbprint("\u200ea1 b2:c3\td4 "); got != "A1B2C3D4" {
		t.Errorf("CleanThumbprint = %q", got)
	}
}
