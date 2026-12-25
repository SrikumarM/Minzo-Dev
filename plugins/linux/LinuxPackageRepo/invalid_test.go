// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before a repository file or key is written, the key is downloaded or the
// cache is updated. Both are recorded as calls.
func TestInvalid(t *testing.T) {
	apt := map[string]string{"NAME": "tools", "URI": "https://repo.example.com/apt", "SUITE": "stable",
		"KEYURL": "https://repo.example.com/key", "UPDATECACHE": "true"}
	a := func(kv ...string) map[string]string { return negtest.With(apt, kv...) }
	rpm := map[string]string{"NAME": "tools", "BASEURL": "https://repo.example.com/el9", "GPGKEY": "https://repo.example.com/key",
		"UPDATECACHE": "true"}
	r := func(kv ...string) map[string]string { return negtest.With(rpm, kv...) }
	aptCases := []negtest.Case{
		{"name missing", a("NAME", ""), "name is required"},
		{"name spaces", a("NAME", "   "), "name is required"},
		{"name only a newline", a("NAME", "\n"), "name is required"},
		{"name with a slash", a("NAME", "a/b"), "not valid"},
		{"name dot dot", a("NAME", ".."), "not valid"},
		{"name dot dot slash", a("NAME", "../../etc/cron.d/x"), "not valid"},
		{"name starting with a dot", a("NAME", ".hidden"), "not valid"},
		{"name with a space", a("NAME", "my repo"), "not valid"},
		{"state unknown", a("STATE", "gone"), "input state"},
		{"enabled yes", a("ENABLED", "yes"), "input enabled"},
		{"enabled 1", a("ENABLED", "1"), "input enabled"},
		{"updateCache maybe", a("UPDATECACHE", "maybe"), "input updateCache"},
		{"uri missing", a("URI", ""), "uri is required"},
		{"uri spaces", a("URI", "   "), "uri is required"},
		{"uri not a URL", a("URI", "repo.example.com"), "input uri"},
		{"uri with user info", a("URI", "https://user:secret@repo.example.com/apt"), "input uri"},
		{"uri with a newline", a("URI", "https://a\nSigned-By: /dev/null"), "input uri"},
		{"suite with a newline", a("SUITE", "stable\nTrusted: yes"), "input suite"},
		{"suite with a space", a("SUITE", "stable main"), "input suite"},
		{"keyUrl http", a("KEYURL", "http://repo.example.com/key"), "https URL"},
		{"keyUrl ftp", a("KEYURL", "ftp://repo.example.com/key"), "https URL"},
		{"keyUrl file", a("KEYURL", "file:///etc/passwd"), "https URL"},
		{"keyUrl hostless", a("KEYURL", "https:///key"), "https URL"},
		{"keyUrl opaque", a("KEYURL", "https:key"), "https URL"},
		{"keyUrl no scheme", a("KEYURL", "repo.example.com/key"), "input keyUrl"},
		{"keyUrl with user info", a("KEYURL", "https://user:secret@repo.example.com/key"), "input keyUrl"},
		{"keyUrl with a newline", a("KEYURL", "https://a/key\nx"), "input keyUrl"},
	}
	for _, p := range negtest.Injections {
		aptCases = append(aptCases, negtest.Case{"NAME " + p[0], a("NAME", p[1]), "name"})
		aptCases = append(aptCases, negtest.Case{"NAME " + p[0] + " absent", a("NAME", p[1], "STATE", "absent"), "name"})
		aptCases = append(aptCases, negtest.Case{"URI " + p[0], a("URI", p[1]), "input uri"})
		aptCases = append(aptCases, negtest.Case{"KEYURL " + p[0], a("KEYURL", p[1]), "input keyUrl"})
	}
	rpmCases := []negtest.Case{
		{"baseurl missing", r("BASEURL", ""), "baseurl is required"},
		{"baseurl not a URL", r("BASEURL", "repo.example.com/el9"), "input baseurl"},
		{"baseurl with user info", r("BASEURL", "https://user:secret@repo.example.com/el9"), "input baseurl"},
		{"baseurl with a newline", r("BASEURL", "https://a\ngpgcheck=0"), "input baseurl"},
		{"gpgkey not a URL", r("GPGKEY", "key.asc"), "input gpgkey"},
		{"gpgkey with user info", r("GPGKEY", "https://user:secret@repo.example.com/key"), "input gpgkey"},
		{"gpgkey with a newline", r("GPGKEY", "https://a/key\ngpgcheck=0"), "input gpgkey"},
	}
	for _, p := range negtest.Injections {
		rpmCases = append(rpmCases, negtest.Case{"NAME " + p[0], r("NAME", p[1]), "name"})
		rpmCases = append(rpmCases, negtest.Case{"BASEURL " + p[0], r("BASEURL", p[1]), "input baseurl"})
		rpmCases = append(rpmCases, negtest.Case{"GPGKEY " + p[0], r("GPGKEY", p[1]), "input gpgkey"})
	}
	for tool, cases := range map[string][]negtest.Case{"apt-get": aptCases, "dnf": rpmCases, "zypper": rpmCases} {
		t.Run(tool, func(t *testing.T) {
			negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
				m := &machine{}
				m.sys = sys{
					root: dir,
					has:  func(n string) bool { return n == tool },
					run:  func(n string, a ...string) error { m.calls = append(m.calls, n+" "+strings.Join(a, " ")); return nil },
					get:  func(u string) ([]byte, error) { m.calls = append(m.calls, "get "+u); return []byte(armored), nil },
				}
				m.write(t, "/etc/os-release", "ID=debian\nVERSION_CODENAME=trixie\n")
				return dir, func(checkOnly bool) (bool, []string, error) {
					r := &task.Run{CheckOnly: checkOnly}
					err := run(r, m.sys)
					return r.Changed, m.calls, err
				}
			})
		})
	}
}

// A URL that fails to parse, or has no scheme, is refused without showing a password it holds.
func TestURLErrorHidesPassword(t *testing.T) {
	for _, v := range []string{"//user:s3cretpw@host/x", "https://u:s3cretpw@x/%zz"} {
		err := checkURL("uri", v)
		if err == nil || strings.Contains(err.Error(), "s3cretpw") {
			t.Errorf("checkURL(%q) = %v", v, err)
		}
	}
}
