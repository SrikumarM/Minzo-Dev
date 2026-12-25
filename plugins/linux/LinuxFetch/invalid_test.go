// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

func sandbox(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "stage"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUILD_ARTIFACTSTAGINGDIRECTORY", filepath.Join(dir, "stage"))
}

// Every bad input fails with an error naming it before anything is copied, also in checkOnly.
func TestInvalid(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the paths are Linux paths")
	}
	base := map[string]string{"SRC": "{dir}/f", "DEST": "out/", "FLAT": "true"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"src missing", w("SRC", ""), "src is required"},
		{"src spaces", w("SRC", "  "), "src is required"},
		{"src only a newline", w("SRC", "\n"), "src is required"},
		{"src relative", w("SRC", "f"), "absolute path"},
		{"src dot dot", w("SRC", ".."), "absolute path"},
		{"src tilde", w("SRC", "~/f"), "absolute path"},
		{"src with a dot dot part", w("SRC", "{wd}/../../f"), "without .. parts"},
		{"src the root", w("SRC", "/"), "input src"},
		{"src newline inside", w("SRC", "{dir}/f\n/etc/shadow"), "one line"},
		{"src escape", w("SRC", "{dir}/f\x1b[31m"), "one line"},
		{"src not there", w("SRC", "{dir}/nope"), "does not exist"},
		{"src a folder", w("SRC", "{dir}"), "is a folder"},
		{"src a folder, failOnMissing false", w("SRC", "{dir}", "FAILONMISSING", "false"), "is a folder"},
		{"src a device", w("SRC", "/dev/null"), "not a regular file"},
		{"dest missing", w("DEST", ""), "dest is required"},
		{"dest spaces", w("DEST", "   "), "dest is required"},
		{"dest only a newline", w("DEST", "\n"), "dest is required"},
		{"dest dot dot", w("DEST", ".."), "without .. parts"},
		{"dest climbing", w("DEST", "a/../../x"), "without .. parts"},
		{"dest tilde", w("DEST", "~/x"), "input dest"},
		{"dest absolute outside", w("DEST", "/etc/x"), "outside the staging folder"},
		{"dest the sandbox", w("DEST", "{dir}/f"), "outside the staging folder"},
		{"dest the root", w("DEST", "/"), "outside the staging folder"},
		{"dest newline inside", w("DEST", "a\nb"), "one line"},
		{"dest tab inside", w("DEST", "a\tb"), "one line"},
		{"flat yes", w("FLAT", "yes"), "input flat"},
		{"flat 1", w("FLAT", "1"), "input flat"},
		{"failOnMissing no", w("FAILONMISSING", "no"), "input failOnMissing"},
		{"validateChecksum on", w("VALIDATECHECKSUM", "on"), "input validateChecksum"},
		{"no staging folder", w("SRC", "{dir}/f", "DEST", "x", "MZSTAGE", "unset"), "BUILD_ARTIFACTSTAGINGDIRECTORY"},
	}
	cases = append(cases, negtest.Inject("SRC", base, "input src")...)
	cases = append(cases, negtest.Inject("FLAT", base, "input flat")...)
	cases = append(cases, negtest.Inject("FAILONMISSING", base, "input failOnMissing")...)
	cases = append(cases, negtest.Inject("VALIDATECHECKSUM", base, "input validateChecksum")...)
	for _, c := range negtest.Inject("DEST", base, "input dest") {
		if v := c.In["DEST"]; strings.ContainsAny(v, "\x00\n") || strings.HasPrefix(v, "-") {
			cases = append(cases, c) // the others are plain file names: TestInjectionIsLiteral
		}
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		sandbox(t, dir)
		if os.Getenv("INPUT_MZSTAGE") == "unset" {
			t.Setenv("BUILD_ARTIFACTSTAGINGDIRECTORY", "")
		}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r)
			return r.Changed, nil, err
		}
	})
}

// Shell syntax in dest is only part of a file name in the staging folder.
func TestInjectionIsLiteral(t *testing.T) {
	e := setup(t)
	for _, p := range negtest.Injections {
		if strings.ContainsAny(p[1], "\x00\n") || strings.HasPrefix(p[1], "-") {
			continue
		}
		_, got, err := e.try(false, "DEST", p[1], "FLAT", "true")
		if err != nil || got["dest"] != filepath.Join(e.stage, p[1]) {
			t.Errorf("%s: dest %q, err %v", p[0], got["dest"], err)
		}
	}
}

// FuzzInputs: any inputs give success or an error, never a panic, a write outside the staging folder, a
// write in checkOnly, or an output after an error. A src outside the sandbox is not read.
func FuzzInputs(f *testing.F) {
	f.Add("{dir}/f", "out/", "true", "", "", false)
	f.Add("{dir}/f", "a/b", "false", "false", "false", true)
	f.Add("{dir}/nope", "x", "", "false", "", false)
	f.Add("{dir}", "x", "", "", "", false)
	f.Add("", "", "", "", "", false)
	f.Add("f", "..", "yes", "1", "on", false)
	f.Add("{dir}/f", "{dir}/stage/x", "true", "", "", false)
	f.Add("{dir}/f", "/etc/x", "true", "", "", false)
	for _, p := range negtest.Injections {
		f.Add("{dir}/"+p[1], p[1], p[1], p[1], p[1], false)
		f.Add("{dir}/f", p[1], "true", "", "", false)
	}
	f.Fuzz(func(t *testing.T, src, dest, flat, failOnMissing, validate string, checkOnly bool) {
		if runtime.GOOS == "windows" {
			t.Skip("the paths are Linux paths")
		}
		dir := t.TempDir()
		sandbox(t, dir)
		src = strings.ReplaceAll(src, "{dir}", dir)
		dest = strings.ReplaceAll(dest, "{dir}", dir)
		in := map[string]string{"SRC": src, "DEST": dest, "FLAT": flat, "FAILONMISSING": failOnMissing, "VALIDATECHECKSUM": validate}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte, so the agent cannot pass one
			}
			t.Setenv("INPUT_"+k, v)
		}
		task.Out = io.Discard
		if o, err := readInputs(); err == nil {
			if rel, err := filepath.Rel(dir, o.src); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return
			}
		}
		outside := negtest.Snapshot(t, dir)
		var out strings.Builder
		task.Out = &out
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r)
		after := negtest.Snapshot(t, dir)
		if (err != nil || checkOnly) && after != outside {
			t.Fatalf("wrote something (err %v, checkOnly %v)", err, checkOnly)
		}
		if err != nil && strings.Contains(out.String(), "setvariable") {
			t.Fatalf("a failed run set outputs: %s", out.String())
		}
		stage := filepath.Join(dir, "stage")
		for _, line := range strings.Split(after, "\n") {
			if line != "" && !strings.Contains(outside, line) && !strings.HasPrefix(line, stage+"/") && !strings.HasPrefix(line, stage+" ") {
				t.Fatalf("wrote outside the staging folder: %s", line)
			}
		}
	})
}
