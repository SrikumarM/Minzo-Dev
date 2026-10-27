// SPDX-License-Identifier: Apache-2.0

package demoseed

import (
	"strings"
	"testing"
)

// TestRefusals covers the guards of plan R25 against a fake database state.
func TestRefusals(t *testing.T) {
	ok := Facts{Flag: true, EnabledAdmin: true}
	for _, c := range []struct {
		name string
		f    Facts
		want string // "": runs; else part of the one refusal
	}{
		{"ready, public URL unset", ok, ""},
		{"ready, loopback host", Facts{Flag: true, EnabledAdmin: true, PublicURL: "http://localhost:8080"}, ""},
		{"ready, loopback address", Facts{Flag: true, EnabledAdmin: true, PublicURL: "https://127.0.0.1:8443"}, ""},
		{"ready, IPv6 loopback", Facts{Flag: true, EnabledAdmin: true, PublicURL: "http://[::1]:8080"}, ""},
		{"no flag", Facts{EnabledAdmin: true}, "--i-understand-this-is-demo-data"},
		{"no flag, nothing else known", Facts{}, "--i-understand-this-is-demo-data"},
		{"no admin", Facts{Flag: true}, "no enabled global Admin"},
		{"real work", Facts{Flag: true, EnabledAdmin: true, Foreign: 1}, "not demo data"},
		{"remote host", Facts{Flag: true, EnabledAdmin: true, PublicURL: "https://example.com"}, "loopback"},
		{"look-alike host", Facts{Flag: true, EnabledAdmin: true, PublicURL: "http://localhost.example.com"}, "loopback"},
		{"not a URL", Facts{Flag: true, EnabledAdmin: true, PublicURL: "::"}, "loopback"},
	} {
		got := Refusals(c.f)
		switch {
		case c.want == "" && got != nil:
			t.Errorf("%s: refused: %v", c.name, got)
		case c.want != "" && (len(got) != 1 || !strings.Contains(got[0], c.want)):
			t.Errorf("%s: refusals %v, want one naming %q", c.name, got, c.want)
		}
	}
	if got := Refusals(Facts{Flag: true, PublicURL: "https://example.com", Foreign: 3}); len(got) != 3 {
		t.Errorf("every failing guard is named, got %v", got)
	}
}
