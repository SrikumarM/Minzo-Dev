// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before a package changes. The fake answers the read-only queries (dpkg-query,
// rpm -q, apk info, simulated upgrades) and records every other call; none is allowed here.
func TestInvalid(t *testing.T) {
	base := map[string]string{"NAMES": "curl", "STATE": "latest", "UPDATECACHE": "true"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"names missing", w("NAMES", ""), "names is required"},
		{"names spaces", w("NAMES", "   "), "names is required"},
		{"names only a newline", w("NAMES", "\n"), "names is required"},
		{"names only commas", w("NAMES", " , ,\n"), "names is required"},
		{"a name with a space", w("NAMES", "my pkg"), "not valid"},
		{"one bad name among good", w("NAMES", "git, curl;echo INJECTED"), "not valid"},
		{"glob", w("NAMES", "*"), "not valid"},
		{"glob in a name", w("NAMES", "lib*"), "not valid"},
		{"version pin", w("NAMES", "curl=8.1"), "not valid"},
		{"architecture", w("NAMES", "libc6:i386"), "not valid"},
		{"path", w("NAMES", "/tmp/evil.deb"), "not valid"},
		{"dot dot", w("NAMES", "../evil"), "not valid"},
		{"state unknown", w("STATE", "removed"), "input state"},
		{"updateCache yes", w("UPDATECACHE", "yes"), "input updateCache"},
		{"updateCache maybe", w("UPDATECACHE", "maybe"), "input updateCache"},
		{"use unknown", w("USE", "pacman"), "input use"},
		{"use apt-get", w("USE", "apt-get"), "input use"},
		{"use not on PATH", w("USE", "zypper"), "input use"},
	}
	cases = append(cases, negtest.Inject("NAMES", base, "not valid")...)
	cases = append(cases, negtest.Inject("USE", base, "input use")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		f := &fake{tools: "apt-get", installed: map[string]string{"git": ok}}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, f.run, f.has)
			return r.Changed, f.calls, err
		}
	})
}
