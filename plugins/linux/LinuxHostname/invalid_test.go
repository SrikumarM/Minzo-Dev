// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

var invalidCases = func() []negtest.Case {
	base := map[string]string{"NAME": "web2", "UPDATEHOSTS": "true"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name with a space", w("NAME", "web 2"), "input name"},
		{"name with an underscore", w("NAME", "web_2"), "input name"},
		{"name starts with a hyphen", w("NAME", "-web"), "input name"},
		{"name ends with a hyphen", w("NAME", "web-"), "input name"},
		{"label starts with a hyphen", w("NAME", "web.-x"), "input name"},
		{"label too long", w("NAME", strings.Repeat("a", 64)), "input name"},
		{"name too long", w("NAME", strings.Repeat("a.", 32)+"a"), "input name"},
		{"name huge", w("NAME", strings.Repeat("a", 100000)), "input name"},
		{"empty label", w("NAME", "web..example"), "input name"},
		{"leading dot", w("NAME", ".web"), "input name"},
		{"trailing dot", w("NAME", "web."), "input name"},
		{"only a dot", w("NAME", "."), "input name"},
		{"dot dot", w("NAME", ".."), "input name"},
		{"a path", w("NAME", "/etc/passwd"), "input name"},
		{"a relative path", w("NAME", "../x"), "input name"},
		{"a backslash", w("NAME", `web\2`), "input name"},
		{"non-ASCII", w("NAME", "wéb"), "input name"},
		{"a colon", w("NAME", "web:2"), "input name"},
		{"use unknown", w("USE", "freebsd"), "input use"},
		{"use injection", w("USE", "debian;echo INJECTED"), "input use"},
		{"an at sign", w("NAME", "root@web"), "input name"},
		{"a tab inside", w("NAME", "web\t2"), "input name"},
		{"an IPv6 address", w("NAME", "::1"), "input name"},
		{"updateHosts yes", w("UPDATEHOSTS", "yes"), "input updateHosts"},
		{"updateHosts 1", w("UPDATEHOSTS", "1"), "input updateHosts"},
		{"updateHosts -1", w("UPDATEHOSTS", "-1"), "input updateHosts"},
		{"updateHosts injection", w("UPDATEHOSTS", "true;echo INJECTED"), "input updateHosts"},
	}
	cases = append(cases, negtest.Inject("NAME", base, "input name")...)
	cases = append(cases, negtest.Inject("UPDATEHOSTS", base, "input updateHosts")...)
	cases = append(cases, negtest.Inject("USE", base, "input use")...)
	return cases
}()

// Every bad input fails before anything is run or written; the kernel and both files differ, so a
// run that got past validation would change something.
func TestInvalid(t *testing.T) {
	negtest.Run(t, invalidCases, func(t *testing.T, dir string) (string, negtest.Try) {
		f := newFake(t, dir, "web1\n", "127.0.1.1 web1\n", "web1", "hostname", "hostnamectl", "systemd")
		// Only etc: Windows updates the time of the freshly made run folder late, which is no change of ours.
		return filepath.Join(dir, "etc"), func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, f.sys())
			return r.Changed, f.calls, err
		}
	})
}

// FuzzInputs: no panic, and an error never comes after a change.
func FuzzInputs(f *testing.F) {
	f.Add("web2", "true")
	f.Add("web01.example.com", "")
	for _, c := range invalidCases {
		f.Add(c.In["NAME"], c.In["UPDATEHOSTS"])
	}
	task.Out = io.Discard
	f.Fuzz(func(t *testing.T, name, updateHosts string) {
		if os.Setenv("INPUT_NAME", name) != nil || os.Setenv("INPUT_UPDATEHOSTS", updateHosts) != nil {
			return // the environment cannot hold it (a NUL byte), so the agent cannot pass it
		}
		defer os.Unsetenv("INPUT_NAME")
		defer os.Unsetenv("INPUT_UPDATEHOSTS")
		dir := t.TempDir()
		fk := newFake(t, dir, "web1\n", "127.0.1.1 web1\n", "web1", "hostname")
		before := negtest.Snapshot(t, dir)
		r := &task.Run{}
		err := run(r, fk.sys())
		if err != nil {
			if r.Changed || len(fk.calls) != 0 || negtest.Snapshot(t, dir) != before {
				t.Fatalf("error %v after a change: calls %q", err, fk.calls)
			}
			return
		}
		if !validName(strings.TrimSpace(name)) {
			t.Fatalf("name %q was taken", name)
		}
	})
}
