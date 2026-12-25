// SPDX-License-Identifier: Apache-2.0

package proxylist

import (
	"strings"
	"testing"
)

func TestProxyList(t *testing.T) {
	good := map[string]string{
		"proxy.example.com:8080":            "proxy.example.com:8080",
		"proxy":                             "proxy",
		"10.0.0.5:3128":                     "10.0.0.5:3128",
		"[fd00::1]:8080":                    "[fd00::1]:8080",
		" http=a:80 ;HTTPS=b:443; ":         "http=a:80;https=b:443",
		"socks=s:1080":                      "socks=s:1080",
		"ftp=f:21;http=h_1.corp.local:8080": "ftp=f:21;http=h_1.corp.local:8080",
	}
	for in, want := range good {
		if got, err := Proxy("proxy", in); err != nil || got != want {
			t.Errorf("Proxy(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{";", "http://p:80", "p:0", "p:65536", "p:080", "p:x", "p:", ":80", "fd00::1", "[fd00::1%3]:80",
		"a:80;b:81", "http=a:80;b:81", "gopher=a:70", "http=a:80;http=b:81", "-p:80", "p-:80", "a..b:80", "a b:80", "a:80:90", "http=", "=a:80"} {
		if _, err := Proxy("proxy", in); err == nil || !strings.Contains(err.Error(), "the input proxy") {
			t.Errorf("Proxy(%q) = %v, want an error naming the input", in, err)
		}
	}
}

func TestBypassList(t *testing.T) {
	t.Setenv("INPUT_BYPASS", "<Local>, *.example.com;10.*\n[fd00::1]:80\r\nhost-1:8080, <-loopback>")
	if got, err := Bypass("bypass"); err != nil || got != "<local>;*.example.com;10.*;[fd00::1]:80;host-1:8080;<-loopback>" {
		t.Errorf("got %q, %v", got, err)
	}
	for _, in := range []string{"-x", "a b", "<other>", "a\tb", "x|y", "$(x)", "a`b", `a"b`, "a&b", strings.Repeat("a", 256)} {
		t.Setenv("INPUT_BYPASS", in)
		if _, err := Bypass("bypass"); err == nil || !strings.Contains(err.Error(), "the input bypass") {
			t.Errorf("Bypass(%q) = %v", in, err)
		}
	}
}
