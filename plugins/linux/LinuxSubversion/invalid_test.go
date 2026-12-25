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

// Every bad input fails before svn runs anything that changes the machine.
func TestInvalid(t *testing.T) {
	base := map[string]string{"REPO": repo, "DEST": "{dir}/wc"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"repo missing", w("REPO", ""), "repo is required"},
		{"repo spaces", w("REPO", "   "), "repo is required"},
		{"repo only a newline", w("REPO", "\n"), "repo is required"},
		{"repo a path", w("REPO", "/srv/svn/repo"), "input repo"},
		{"repo unknown scheme", w("REPO", "ftp://h/repo"), "input repo"},
		{"repo no host", w("REPO", "https:///repo"), "input repo"},
		{"repo space", w("REPO", "https://h/a b"), "input repo"},
		{"repo with password", w("REPO", "https://bob:pw@h/repo"), "input password instead"},
		{"dest missing", w("DEST", ""), "dest is required"},
		{"dest whitespace", w("DEST", " "), "dest is required"},
		{"dest relative", w("DEST", "wc"), "input dest"},
		{"dest dotdot", w("DEST", "{dir}/../wc"), "input dest"},
		{"dest root", w("DEST", "/"), "input dest"},
		{"dest with @", w("DEST", "{dir}/w@c"), "must not hold @"},
		{"dest a file", w("DEST", "{dir}/file"), "is a file"},
		{"dest other files", w("DEST", "{dir}/full"), "not a working copy"},
		{"revision abc", w("REVISION", "abc"), "input revision"},
		{"revision negative", w("REVISION", "-1"), "input revision"},
		{"revision huge", w("REVISION", "99999999999999999999"), "input revision"},
		{"revision range", w("REVISION", "1:5"), "input revision"},
		{"force yes", w("FORCE", "yes"), "input force"},
		{"inPlace 1", w("INPLACE", "1"), "input inPlace"},
		{"checkout no", w("CHECKOUT", "no"), "input checkout"},
		{"update on", w("UPDATE", "on"), "input update"},
		{"export x", w("EXPORT", "x"), "input export"},
		{"switch y", w("SWITCH", "y"), "input switch"},
		{"validateCerts n", w("VALIDATECERTS", "n"), "input validateCerts"},
		{"username space", w("USERNAME", "bo b"), "input username"},
		{"password newline", w("PASSWORD", "a\nb"), "input password"},
		{"executable option", w("EXECUTABLE", "-x"), "input executable"},
		{"executable relative path", w("EXECUTABLE", "bin/svn"), "input executable"},
	}
	for in, want := range map[string]string{"REPO": "input repo", "DEST": "input dest", "REVISION": "input revision",
		"USERNAME": "input username", "EXECUTABLE": "input executable", "FORCE": "input force"} {
		for _, c := range negtest.Inject(in, base, want) {
			if in == "USERNAME" && !strings.ContainsAny(c.In[in], " \n\x00-") {
				continue // x;y, x|y, quotes and the like are a valid user name, passed as one argument
			}
			cases = append(cases, c)
		}
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		os.WriteFile(filepath.Join(dir, "file"), nil, 0o644)
		os.MkdirAll(filepath.Join(dir, "full"), 0o755)
		os.WriteFile(filepath.Join(dir, "full", "x"), nil, 0o644)
		f := newFake(filepath.Join(dir, "wc"))
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, func(inputs) (runner, error) { return f, nil })
			return r.Changed, f.calls, err
		}
	})
}

// FuzzInputs runs the task on the fake with any inputs: no panic, and after an error no change.
func FuzzInputs(f *testing.F) {
	for _, s := range [][7]string{
		{repo, "{dir}/wc", "", "", "", "", "false"},
		{"svn+ssh://bob@h/repo", "{dir}/wc", "12", "bob", "pw", "true", "true"},
		{"file:///srv/repo", "{dir}/w c", "{2026-01-31}", "", "", "", "false"},
		{"ftp://h", "wc", "1:2", "-x", "a\nb", "yes", "false"},
		{"x;echo INJECTED", "$(echo INJECTED)", "`id`", "x|y", "x&y", "", "true"},
		{"-x", "--x", "x'y", `x"y`, "x\ny", "\x00", "false"},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6] == "true")
	}
	f.Fuzz(func(t *testing.T, repoIn, dest, rev, user, pass, export string, checkOnly bool) {
		task.Out = io.Discard
		dir := t.TempDir()
		in := map[string]string{"REPO": repoIn, "DEST": strings.ReplaceAll(dest, "{dir}", dir), "REVISION": rev, "USERNAME": user,
			"PASSWORD": pass, "EXPORT": export}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // the environment cannot carry a NUL byte
			}
			t.Setenv("INPUT_"+k, v)
		}
		if a, err := filepath.Abs(strings.TrimSpace(in["DEST"])); err != nil || !strings.HasPrefix(a, dir) {
			t.Setenv("INPUT_DEST", "")
		}
		before := negtest.Snapshot(t, dir)
		fk := newFake(filepath.Join(dir, "wc"))
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, func(inputs) (runner, error) { return fk, nil })
		if err != nil && len(fk.calls) > 0 && !strings.Contains(err.Error(), "no such path") { // the fake knows only {dir}/wc
			t.Errorf("error %v after calls %q", err, fk.calls)
		}
		if negtest.Snapshot(t, dir) != before {
			t.Error("the sandbox changed") // the fake writes nothing, so nothing may
		}
		if checkOnly && len(fk.calls) > 0 {
			t.Errorf("checkOnly made calls %q", fk.calls)
		}
	})
}
