// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

var invalidBase = map[string]string{"NAME": "Asia/Singapore"}

func invalidCases() []negtest.Case {
	w := func(kv ...string) map[string]string { return negtest.With(invalidBase, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name absolute", w("NAME", "/etc/passwd"), "input name"},
		{"name absolute zone", w("NAME", "/usr/share/zoneinfo/UTC"), "input name"},
		{"name root", w("NAME", "/"), "input name"},
		{"name dot", w("NAME", "."), "input name"},
		{"name dot dot", w("NAME", ".."), "input name"},
		{"name climbs out", w("NAME", "../../../etc/passwd"), "input name"},
		{"name climbs out midway", w("NAME", "Asia/../../etc/passwd"), "input name"},
		{"name hidden", w("NAME", ".hidden"), "input name"},
		{"name hidden part", w("NAME", "Asia/.x"), "input name"},
		{"name dash part", w("NAME", "Asia/-x"), "input name"},
		{"name trailing slash", w("NAME", "Asia/"), "input name"},
		{"name double slash", w("NAME", "Asia//Singapore"), "input name"},
		{"name backslash", w("NAME", `Asia\Singapore`), "input name"},
		{"name space", w("NAME", "Asia Singapore"), "input name"},
		{"name tab", w("NAME", "Asia\tSingapore"), "input name"},
		{"name drive", w("NAME", "C:/Windows"), "input name"},
		{"name tilde", w("NAME", "~/zone"), "input name"},
		{"name glob", w("NAME", "Asia/*"), "input name"},
		{"name too long", w("NAME", strings.Repeat("a", 256)), "input name"},
		{"name a table", w("NAME", "zone.tab"), "input name"},
		{"name a folder", w("NAME", "Asia"), "input name"},
		{"name empty file", w("NAME", "Empty"), "input name"},
		{"name unknown", w("NAME", "Mars/Olympus"), "input name"},
		{"name wrong case", w("NAME", "asia/singapore"), "input name"}, // the case-sensitive Linux file system
		{"hwclock unknown", w("HWCLOCK", "GMT"), "input hwclock"},
		{"hwclock yes", w("HWCLOCK", "yes"), "input hwclock"},
		{"hwclock 1", w("HWCLOCK", "1"), "input hwclock"},
		{"hwclock both", w("HWCLOCK", "UTC,local"), "input hwclock"},
		{"name bad, hwclock bad", w("NAME", "../x", "HWCLOCK", "x"), "input name"},
	}
	cases = append(cases, negtest.Inject("NAME", invalidBase, "input name")...)
	return append(cases, negtest.Inject("HWCLOCK", invalidBase, "input hwclock")...)
}

// Every bad input fails before anything changes, with systemd (timedatectl) and without (relinking).
func TestInvalid(t *testing.T) {
	for _, systemd := range []bool{false, true} {
		negtest.Run(t, invalidCases(), func(t *testing.T, dir string) (string, negtest.Try) {
			root := fakeRoot(t, dir, "/usr/share/zoneinfo/UTC", "UTC\n")
			f := &fake{localRTC: "no"}
			return root, func(checkOnly bool) (bool, []string, error) {
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, root, 0, systemd, f.run)
				return r.Changed, f.calls, err
			}
		})
	}
	// Hwclock asked for where no systemd runs: refused, nothing changed.
	negtest.Run(t, []negtest.Case{{"hwclock without systemd", negtest.With(invalidBase, "HWCLOCK", "local"), "input hwclock"}},
		func(t *testing.T, dir string) (string, negtest.Try) {
			root := fakeRoot(t, dir, "/usr/share/zoneinfo/UTC", "UTC\n")
			f := &fake{localRTC: "no"}
			return root, func(checkOnly bool) (bool, []string, error) {
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, root, 0, false, f.run)
				return r.Changed, f.calls, err
			}
		})
}

// FuzzInputs: no panic; after an error no changing call and the machine folder as it was; checkOnly changes nothing.
func FuzzInputs(f *testing.F) {
	f.Add("Asia/Singapore", "", false, false)
	f.Add("UTC", "local", true, false)
	f.Add("Asia/Singapore", "UTC", true, true)
	f.Add("Asia/Singapore", "local", false, false)
	for _, c := range invalidCases() {
		f.Add(c.In["NAME"], c.In["HWCLOCK"], false, false)
		f.Add(c.In["NAME"], c.In["HWCLOCK"], true, true)
	}
	f.Fuzz(func(t *testing.T, name, hwclock string, systemd, checkOnly bool) {
		if strings.ContainsRune(name, 0) || strings.ContainsRune(hwclock, 0) {
			return // the agent passes inputs as environment variables, which cannot hold a NUL byte
		}
		task.Out = io.Discard
		t.Setenv("INPUT_NAME", name)
		t.Setenv("INPUT_HWCLOCK", hwclock)
		root := fakeRoot(t, t.TempDir(), "/usr/share/zoneinfo/UTC", "UTC\n")
		before := negtest.Snapshot(t, root)
		fk := &fake{localRTC: "no"}
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, root, 0, systemd, fk.run)
		unchanged := negtest.Snapshot(t, root) == before
		if (err != nil || checkOnly) && (len(fk.calls) != 0 || !unchanged) {
			t.Fatalf("err %v checkOnly %v: calls %q, folder unchanged %v", err, checkOnly, fk.calls, unchanged)
		}
		if link, _ := readState(t, root); err == nil && !checkOnly && !systemd && link != zoneinfo+"/"+strings.TrimSpace(name) {
			t.Fatalf("succeeded for %q but /etc/localtime links to %q", name, link)
		}
	})
}
