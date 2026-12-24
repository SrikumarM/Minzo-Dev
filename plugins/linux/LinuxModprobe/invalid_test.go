// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// sandboxRoot fills dir as a machine with br_netfilter loaded and unix built in.
func sandboxRoot(t *testing.T, dir string) {
	t.Helper()
	for _, d := range []string{"proc", "sys/module/br_netfilter", "sys/module/unix", "etc/modules-load.d", "etc/modprobe.d"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "proc", "modules"), []byte("br_netfilter 32768 0 - Live 0x0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "etc", "modprobe.d", "dummy.conf"), []byte("options dummy old=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Windows updates a folder's time in its parent lazily, so a snapshot taken now would differ later
	// with nothing changed; a fixed time set deepest first leaves nothing pending.
	var paths []string
	filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error { paths = append(paths, p); return err })
	when := time.Unix(1700000000, 0)
	for i := len(paths) - 1; i >= 0; i-- {
		if err := os.Chtimes(paths[i], when, when); err != nil {
			t.Fatal(err)
		}
	}
}

// Every bad input fails before modprobe runs or a boot file changes.
func TestInvalid(t *testing.T) {
	asRoot(t, 0)
	base := map[string]string{"NAME": "dummy", "PARAMS": "numdummies=2", "STATE": "present", "PERSISTENT": "present"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name only a CRLF", w("NAME", "\r\n"), "name is required"},
		{"name with a space", w("NAME", "my mod"), "input name"},
		{"name with a dot", w("NAME", "dummy.ko"), "input name"},
		{"name a path", w("NAME", "/lib/modules/x.ko"), "input name"},
		{"name relative path", w("NAME", "../../etc/passwd"), "input name"},
		{"name dot dot", w("NAME", ".."), "input name"},
		{"name the root", w("NAME", "/"), "input name"},
		{"name with a tab", w("NAME", "a\tb"), "input name"},
		{"name unicode", w("NAME", "dümmy"), "input name"},
		{"name too long", w("NAME", strings.Repeat("a", 56)), "input name"},
		{"name huge", w("NAME", strings.Repeat("a", 100000)), "input name"},
		{"params no equals", w("PARAMS", "numdummies"), "input params"},
		{"params empty key", w("PARAMS", "=2"), "input params"},
		{"params empty value", w("PARAMS", "n="), "input params"},
		{"params key starts with dash", w("PARAMS", "-n=1"), "input params"},
		{"params option", w("PARAMS", "--force"), "input params"},
		{"params second item bad", w("PARAMS", "a=1 b"), "input params"},
		{"params newline", w("PARAMS", "a=1\nb=2"), "input params"},
		{"params CR", w("PARAMS", "a=1\rb=2"), "input params"},
		{"params dot key", w("PARAMS", "a.b=1"), "input params"},
		{"params space in quotes", w("PARAMS", `a="x y"`), "input params"},
		{"params value too long", w("PARAMS", "a="+strings.Repeat("x", 256)), "input params"},
		{"params twice", w("PARAMS", "a=1 a=2"), "sets a twice"},
		{"params twice, dash spelling", w("PARAMS", "a_b=1 a-b=2"), "sets a_b twice"},
		{"state unknown", w("STATE", "loaded"), "input state"},
		{"state true", w("STATE", "true"), "input state"},
		{"state injection", w("STATE", "present;echo INJECTED"), "input state"},
		{"persistent unknown", w("PERSISTENT", "yes"), "input persistent"},
		{"persistent bool", w("PERSISTENT", "true"), "input persistent"},
		{"persistent injection", w("PERSISTENT", "present`echo INJECTED`"), "input persistent"},
		{"absent with params", w("STATE", "absent", "PERSISTENT", "absent"), "input params"},
		{"absent and persistent present", w("STATE", "absent", "PARAMS", ""), "conflict"},
		{"built-in cannot be unloaded", w("NAME", "unix", "STATE", "absent", "PARAMS", "", "PERSISTENT", "absent"), "built into the kernel"},
	}
	cases = append(cases, negtest.Inject("NAME", base, "input name")...)
	for _, p := range negtest.Injections {
		if p[0] != "dash" && p[0] != "double dash" { // a value such as -1 is valid: the item still starts with its key
			cases = append(cases, negtest.Case{Name: "params value " + p[0], In: w("PARAMS", "a="+p[1]), Want: "input params"})
		}
		cases = append(cases, negtest.Case{Name: "params key " + p[0], In: w("PARAMS", p[1]+"=1"), Want: "input params"})
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		sandboxRoot(t, dir)
		f := &fake{}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, dir, f.run)
			return r.Changed, f.calls, err
		}
	})
}

// FuzzInputs: no panic, and an error never comes after a modprobe call or a file change.
func FuzzInputs(f *testing.F) {
	f.Add("dummy", "numdummies=2", "present", "present", false)
	f.Add("br-netfilter", "", "absent", "absent", true)
	f.Add("unix", "", "absent", "disabled", false)
	f.Add("-r", "a=1", "present", "present", false)
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "present", "present", false)
	f.Add("dummy", "a=1\nb=2", "", "", false)
	f.Add("dummy", "a=1 a=2", "absent", "present", false)
	f.Add("../etc", "`x`=1", "loaded", "yes", true)
	f.Fuzz(func(t *testing.T, name, params, state, persistent string, checkOnly bool) {
		task.Out = io.Discard
		for _, v := range []string{name, params, state, persistent} {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		asRoot(t, 0)
		dir := t.TempDir()
		sandboxRoot(t, dir)
		t.Setenv("INPUT_NAME", name)
		t.Setenv("INPUT_PARAMS", params)
		t.Setenv("INPUT_STATE", state)
		t.Setenv("INPUT_PERSISTENT", persistent)
		before := negtest.Snapshot(t, dir)
		fk := &fake{}
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, dir, fk.run)
		changedFiles := negtest.Snapshot(t, dir) != before
		if err != nil && (len(fk.calls) != 0 || changedFiles || r.Changed) {
			t.Errorf("error %v after calls %q (files changed %v)", err, fk.calls, changedFiles)
		}
		if checkOnly && (len(fk.calls) != 0 || changedFiles) {
			t.Errorf("checkOnly made calls %q (files changed %v)", fk.calls, changedFiles)
		}
		for _, c := range fk.calls {
			if strings.HasPrefix(c, "-") && !strings.HasPrefix(c, "-- ") && !strings.HasPrefix(c, "-r -- ") {
				t.Errorf("modprobe got %q", c)
			}
		}
	})
}
