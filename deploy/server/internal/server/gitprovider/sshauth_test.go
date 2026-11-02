// SPDX-License-Identifier: Apache-2.0

package gitprovider

import "testing"

// TestSSHAuth: an ssh connection takes a username with a private key (and an optional
// passphrase) or a password, not both, each with optional known hosts; the ssh fields belong to
// it alone.
func TestSSHAuth(t *testing.T) {
	key := "-----BEGIN OPENSSH PRIVATE KEY-----\nAAAA\n-----END OPENSSH PRIVATE KEY-----\n"
	for _, c := range []struct {
		kind string
		a    Auth
		ok   bool
	}{
		{"ssh", Auth{Username: "u", PrivateKey: key}, true},
		{"ssh", Auth{Username: "u", PrivateKey: key, Passphrase: "p"}, true},
		{"ssh", Auth{Username: "u", PrivateKey: key, KnownHosts: "h ssh-ed25519 AAAA"}, true},
		{"ssh", Auth{Username: "u", Password: "p"}, true},
		{"ssh", Auth{Username: "u", Password: "p", KnownHosts: "h ssh-ed25519 AAAA"}, true},
		{"ssh", Auth{Username: "u", Password: "p", PrivateKey: key}, false},
		{"ssh", Auth{Username: "u", Password: "p", Passphrase: "x"}, false},
		{"ssh", Auth{Username: "u"}, false},
		{"ssh", Auth{Username: "u", KnownHosts: "h k"}, false},
		{"ssh", Auth{PrivateKey: key}, false},
		{"ssh", Auth{Password: "p"}, false},
		{"ssh", Auth{Username: "u", PrivateKey: key, Token: "t"}, false},
		{"ssh", Auth{Username: "u", Password: "p", Insecure: true}, false},
		{"ssh", Auth{Username: "u", Password: "p", Kubeconfig: "x"}, false},
		{"ssh", Auth{}, false},
		{"registry", Auth{Username: "u", Password: "p", KnownHosts: "h k"}, false},
		{"generic", Auth{Username: "u", Password: "p", PrivateKey: key}, false},
		{"generic-git", Auth{Passphrase: "p"}, false},
		{"kubernetes", Auth{Token: "t", PrivateKey: key}, false},
		{"kubernetes", Auth{Token: "t"}, true},
	} {
		if err := CheckAuth(c.kind, c.a); (err == nil) != c.ok {
			t.Errorf("%s %+v: %v, want ok %v", c.kind, c.a, err, c.ok)
		}
	}
}

// TestCheckSSHURL: an ssh connection's URL is ssh://host or ssh://host:port and nothing more.
func TestCheckSSHURL(t *testing.T) {
	for _, u := range []string{"ssh://web1.example", "ssh://web1.example:2222", "ssh://10.0.0.5:22", "ssh://[fd00::5]:22", "ssh://[fd00::5]"} {
		if _, err := CheckSSHURL(u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range []string{"", "web1.example", "https://web1.example", "ssh://", "ssh://u@web1.example", "ssh://web1.example/",
		"ssh://web1.example/path", "ssh://web1.example:", "ssh://web1.example:0", "ssh://web1.example:65536", "ssh://web1.example:x",
		"ssh://web1.example?a=b", "ssh://web1.example?", "ssh://web1.example#f", "ssh:web1.example", "ssh://-oProxyCommand=x", "ssh://:22"} {
		if _, err := CheckSSHURL(u); err == nil {
			t.Errorf("%s accepted", u)
		}
	}
}
