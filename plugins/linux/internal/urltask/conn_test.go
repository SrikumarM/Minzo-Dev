// SPDX-License-Identifier: Apache-2.0

package urltask

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"minzo.dev/plugins/internal/httpget"
)

// The url input's credentials and credential headers go to its own host, never from https down to plain http.
func TestForURLCredentials(t *testing.T) {
	t.Setenv("NETRC", filepath.Join(t.TempDir(), "missing"))
	for _, tc := range []struct {
		input, next string
		creds       bool
	}{
		{"https://h/x", "https://h/y", true},
		{"https://h/x", "http://h/y", false}, // a downgrade on the same host
		{"http://h/x", "http://h/y", true},
		{"http://h/x", "https://h/y", true}, // an upgrade keeps them
		{"https://h/x", "https://other/y", false},
	} {
		in, _ := url.Parse(tc.input)
		next, _ := url.Parse(tc.next)
		c := &Conn{URL: in, user: "u", pass: "p"}
		o := c.ForURL(next, httpget.Options{Header: http.Header{"Authorization": {"Bearer t"}, "Cookie": {"a=b"}}})
		got := o.User == "u" && o.Password == "p" && o.Header.Get("Authorization") != "" && o.Header.Get("Cookie") != ""
		none := o.User == "" && o.Password == "" && o.Header.Get("Authorization") == "" && o.Header.Get("Cookie") == ""
		if tc.creds && !got || !tc.creds && !none {
			t.Errorf("%s then %s: user %q password %q headers %v", tc.input, tc.next, o.User, o.Password, o.Header)
		}
	}
}

func TestNetrcParse(t *testing.T) {
	rc := filepath.Join(t.TempDir(), "netrc")
	t.Setenv("NETRC", rc)
	for _, c := range []struct{ text, host, want string }{
		{"machine a login u password p", "a", "u p"},
		{"machine A login u password p", "a", "u p"},
		{"machine a login u password p\ndefault login d password q", "b", "d q"},
		{"default login d password q\nmachine b login u password p", "b", "u p"},
		{"machine a account x login u", "a", "u "},
		{"machine a password p", "a", " "},
		{"login u password p", "a", " "},
		{"macdef init\nmachine a login u password p", "a", " "},
		{"machine", "a", " "},
		{"machine a login", "a", " "},
	} {
		os.WriteFile(rc, []byte(c.text), 0o600)
		if u, p := netrcLogin(c.host); u+" "+p != c.want {
			t.Errorf("%q for %s: %q %q", c.text, c.host, u, p)
		}
	}
	t.Setenv("NETRC", filepath.Join(t.TempDir(), "missing"))
	if u, p := netrcLogin("a"); u != "" || p != "" {
		t.Error("a missing file gave a login")
	}
}
