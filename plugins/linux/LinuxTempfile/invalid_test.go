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

// Every bad input fails with an error naming it before anything is created, also in checkOnly.
func TestInvalid(t *testing.T) {
	base := map[string]string{"PATH": "{dir}", "STATE": "file"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"state unknown", w("STATE", "link"), "input state"},
		{"state absent", w("STATE", "absent"), "input state"},
		{"state two", w("STATE", "file,directory"), "input state"},
		{"state true", w("STATE", "true"), "input state"},
		{"path relative", w("PATH", "x"), "absolute path"},
		{"path dot", w("PATH", "."), "absolute path"},
		{"path dot dot", w("PATH", ".."), "absolute path"},
		{"path tilde", w("PATH", "~/x"), "absolute path"},
		{"path with a dot dot part", w("PATH", "{dir}/a/.."), "without .. parts"},
		{"path newline inside", w("PATH", "{dir}\n/etc"), "one line"},
		{"path tab inside", w("PATH", "{dir}\tx"), "one line"},
		{"path missing folder", w("PATH", "{dir}/nope"), "existing folder"},
		{"path a file", w("PATH", "{dir}/f"), "existing folder"},
		{"prefix slash", w("PREFIX", "a/b"), "input prefix"},
		{"prefix dot dot slash", w("PREFIX", "../x"), "input prefix"},
		{"prefix backslash", w("PREFIX", `a\b`), "input prefix"},
		{"prefix newline", w("PREFIX", "a\nb"), "input prefix"},
		{"prefix tab", w("PREFIX", "a\tb"), "input prefix"},
		{"prefix escape", w("PREFIX", "a\x1b[31m"), "input prefix"},
		{"prefix dash", w("PREFIX", "-rf"), "input prefix"},
		{"prefix double dash", w("PREFIX", "--x"), "input prefix"},
		{"prefix too long", w("PREFIX", strings.Repeat("a", 101)), "input prefix"},
		{"suffix slash", w("SUFFIX", "/etc/x"), "input suffix"},
		{"suffix newline", w("SUFFIX", "a\nb"), "input suffix"},
		{"suffix DEL", w("SUFFIX", "a\x7f"), "input suffix"},
		{"suffix too long", w("SUFFIX", strings.Repeat("a", 101)), "input suffix"},
	}
	cases = append(cases, negtest.Inject("PATH", base, "input path")...)
	cases = append(cases, negtest.Inject("STATE", base, "input state")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		if err := os.WriteFile(filepath.Join(dir, "f"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r)
			return r.Changed, nil, err
		}
	})
}

// Shell syntax in a prefix or suffix is only part of a file name: no shell ever sees it.
func TestInjectionIsLiteral(t *testing.T) {
	for _, p := range negtest.Injections {
		if strings.ContainsAny(p[1], "\x00\n") || strings.HasPrefix(p[1], "-") {
			continue // refused, in TestInvalid
		}
		dir := t.TempDir()
		_, got, _, err := try(t, false, "PATH", dir, "PREFIX", p[1], "SUFFIX", p[1])
		if err != nil || !strings.HasPrefix(filepath.Base(got), p[1]) || !strings.HasSuffix(got, p[1]) || filepath.Dir(got) != dir {
			t.Errorf("%s: path %q, err %v", p[0], got, err)
		}
	}
}

// FuzzInputs: any inputs give success or an error, never a panic, nothing created after an error, and
// nothing created outside the sandbox or in checkOnly.
func FuzzInputs(f *testing.F) {
	f.Add("file", "{dir}", "mz.", "", false)
	f.Add("directory", "{dir}", "a", ".d", true)
	f.Add("", "", "", "", false)
	f.Add("link", "x", "a/b", "/c", false)
	f.Add("file", "{dir}/f", "-x", "\n", false)
	f.Add("file", "{dir}/../x", "..", "..", true)
	for _, p := range negtest.Injections {
		f.Add(p[1], "{dir}/"+p[1], p[1], p[1], false)
		f.Add("file", "{dir}", p[1], p[1], false)
	}
	f.Fuzz(func(t *testing.T, state, path, prefix, suffix string, checkOnly bool) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "f"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TMPDIR", dir) // an empty path stays in the sandbox
		t.Setenv("TMP", dir)
		path = strings.ReplaceAll(path, "{dir}", dir)
		in := map[string]string{"STATE": state, "PATH": path, "PREFIX": prefix, "SUFFIX": suffix}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte, so the agent cannot pass one
			}
			t.Setenv("INPUT_"+k, v)
		}
		task.Out = io.Discard
		o, err := readInputs()
		if err == nil {
			if rel, err := filepath.Rel(dir, o.path); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return // a real folder outside the sandbox: not created in
			}
		}
		before := negtest.Snapshot(t, dir)
		var out strings.Builder
		task.Out = &out
		r := &task.Run{CheckOnly: checkOnly}
		err = run(r)
		after := negtest.Snapshot(t, dir)
		if (err != nil || checkOnly) && after != before {
			t.Fatalf("created something (err %v, checkOnly %v)", err, checkOnly)
		}
		if err != nil && strings.Contains(out.String(), "variable=path") {
			t.Fatalf("a failed run set path: %s", out.String())
		}
		if err == nil && !checkOnly && strings.Count(after, "\n") != strings.Count(before, "\n")+1 {
			t.Fatalf("want exactly one new entry:\n%s", after)
		}
	})
}
