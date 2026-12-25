// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// fuzzInputs are the inputs FuzzInputs sets, in the order of its string arguments.
var fuzzInputs = []string{"NAME", "STATE", "URI", "SUITE", "COMPONENTS", "KEYURL", "BASEURL", "GPGKEY", "ENABLED", "UPDATECACHE"}

// FuzzInputs: no panic; a check-only run writes no file and runs no command; a real run that worked changes
// nothing the second time. The task has no secret input. tools picks the package manager and
// whether the key download returns an armored key, a binary one, or text; the download is a fake.
func FuzzInputs(f *testing.F) {
	for _, s := range [][10]string{
		{"tools", "", "https://repo.example.com/apt", "stable", "main contrib", "https://repo.example.com/key", "", "", "", "true"},
		{"tools", "present", "https://repo.example.com/apt", "", "", "", "", "", "false", ""},
		{"tools", "", "https://repo.example.com/apt", "./", "", "", "", "", "", ""},
		{"tools", "", "", "", "", "", "https://repo.example.com/el9", "https://repo.example.com/key", "", "true"},
		{"tools", "absent", "", "", "", "", "", "", "", "true"},
		{"tools", "", "https://user:Secret-pw1@repo.example.com/apt", "", "", "", "", "", "", ""},
		{"tools", "", "//user:Secret-pw2@repo.example.com/apt", "", "", "", "", "", "", ""},
		{"tools", "", "", "", "", "", "https://u:Secret-pw3@x/%zz", "", "", ""},
		{"../x", "gone", "repo.example.com", "stable\nTrusted: yes", "", "http://k", "", "key.asc", "yes", "maybe"},
		{"x;echo INJECTED", "", "$(echo INJECTED)", "", "", "file:///etc/passwd", "", "", "", ""},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7], s[8], s[9], uint8(0), false)
	}
	f.Fuzz(func(t *testing.T, name, state, uri, suite, components, keyURL, baseurl, gpgkey, enabled, updateCache string, tools uint8, checkOnly bool) {
		task.Out = io.Discard
		in := []string{name, state, uri, suite, components, keyURL, baseurl, gpgkey, enabled, updateCache}
		for i, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+fuzzInputs[i], v)
		}
		tool := []string{"apt-get", "dnf", "yum", "zypper", ""}[tools%5]
		key := []string{armored, "\x99\x01\x0d", "<html>not a key</html>"}[tools/5%3]
		m := &machine{}
		m.sys = sys{
			root: t.TempDir(),
			has:  func(n string) bool { return n == tool },
			run:  func(n string, a ...string) error { m.calls = append(m.calls, n+" "+strings.Join(a, " ")); return nil },
			get:  func(string) ([]byte, error) { return []byte(key), nil },
		}
		m.write(t, "/etc/os-release", "ID=debian\nVERSION_CODENAME=trixie\n")
		before := negtest.Snapshot(t, m.root)
		err := run(&task.Run{CheckOnly: checkOnly}, m.sys)
		if checkOnly && (len(m.calls) > 0 || negtest.Snapshot(t, m.root) != before) {
			t.Fatalf("a check-only run ran %q or changed a file", m.calls)
		}
		if err == nil && !checkOnly {
			m.calls = nil
			if r := (&task.Run{}); run(r, m.sys) != nil || r.Changed || len(m.calls) > 0 {
				t.Fatalf("second run: changed %v, calls %q", r.Changed, m.calls)
			}
		}
	})
}
