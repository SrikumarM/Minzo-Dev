// SPDX-License-Identifier: Apache-2.0

package main

import (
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
	for _, p := range []string{"src/f", "src/in/g", "other/src/h", "d/x"} {
		p = filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	in := inputs{paths: []string{filepath.Join(dir, "src")}, dest: filepath.Join(dir, "have.tgz"), format: "tgz", mode: 0o644}
	es, srcs, err := collect(in)
	if err == nil {
		err = write(in, es, srcs)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// Every bad input fails before the archive is written or a path removed; the sandbox must stay as it was.
func TestInvalid(t *testing.T) {
	base := map[string]string{"PATHS": "{dir}/src", "DEST": "{dir}/out.tgz"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	root := "/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	cases := []negtest.Case{
		{"paths missing", w("PATHS", ""), "paths is required"},
		{"paths spaces", w("PATHS", "   "), "paths is required"},
		{"paths only newlines", w("PATHS", "\n\r\n"), "paths is required"},
		{"paths relative", w("PATHS", "src"), "absolute path"},
		{"paths dot slash", w("PATHS", "./src"), "absolute path"},
		{"paths dot dot", w("PATHS", ".."), "absolute path"},
		{"paths tilde", w("PATHS", "~/src"), "absolute path"},
		{"paths with a dot dot part", w("PATHS", "{dir}/src/../src"), "without .. parts"},
		{"paths second line relative", w("PATHS", "{dir}/src\nsrc"), "absolute path"},
		{"paths the root", w("PATHS", root), "root folder"},
		{"paths a tab inside", w("PATHS", "{dir}/s\trc"), "control character"},
		{"paths missing source", w("PATHS", "{dir}/nope"), "does not exist"},
		{"paths one of two missing", w("PATHS", "{dir}/src\n{dir}/nope"), "does not exist"},
		{"paths one missing with removeSources", w("PATHS", "{dir}/src\n{dir}/nope", "REMOVESOURCES", "true"), "does not exist"},
		{"paths mistyped, removeSources, archive of others there", w("PATHS", "{dir}/sr", "DEST", "{dir}/have.tgz", "REMOVESOURCES", "true"), "does not exist"},
		{"paths all missing and no archive, removeSources", w("PATHS", "{dir}/nope", "REMOVESOURCES", "true"), "does not exist"},
		{"paths twice", w("PATHS", "{dir}/src\n{dir}/src"), "both be src"},
		{"paths same name", w("PATHS", "{dir}/src\n{dir}/other/src"), "both be src"},
		{"paths one inside another", w("PATHS", "{dir}/src\n{dir}/src/in"), "inside {dir}"},
		{"paths a comma is part of the name", w("PATHS", "{dir}/src,{dir}/d"), "does not exist"},
		{"paths with removeSources holding the working folder", w("PATHS", "{dir}/a", "REMOVESOURCES", "true"), "holds the working folder"},
		{"dest missing", w("DEST", ""), "dest is required"},
		{"dest spaces", w("DEST", "  "), "dest is required"},
		{"dest only a newline", w("DEST", "\n"), "dest is required"},
		{"dest relative", w("DEST", "out.tgz"), "absolute path"},
		{"dest dot dot", w("DEST", "../out.tgz"), "absolute path"},
		{"dest with a dot dot part", w("DEST", "{dir}/d/../out.tgz"), "without .. parts"},
		{"dest the root", w("DEST", root), "root folder"},
		{"dest a folder", w("DEST", "{dir}/d"), "set the input format"},
		{"dest a folder with format", w("DEST", "{dir}/d", "FORMAT", "tar"), "is not a file"},
		{"dest ends in a slash", w("DEST", "{dir}/out.tgz/"), "name a file"},
		{"dest folder missing", w("DEST", "{dir}/nope/out.tgz"), "does not exist"},
		{"dest folder a file", w("DEST", "{dir}/src/f/out.tgz"), "inside the path"},
		{"dest folder a file elsewhere", w("DEST", "{dir}/d/x/out.tgz"), "does not exist"},
		{"dest inside the source", w("DEST", "{dir}/src/out.tgz"), "inside the path"},
		{"dest deep inside the source", w("DEST", "{dir}/src/in/out.tgz"), "inside the path"},
		{"dest the source", w("PATHS", "{dir}/src/f", "DEST", "{dir}/src/f", "FORMAT", "tar"), "inside the path"},
		{"dest a newline inside", w("DEST", "{dir}/o\nut.tgz"), "control character"},
		{"dest unknown ending", w("DEST", "{dir}/out.rar"), "set the input format"},
		{"dest no ending", w("DEST", "{dir}/out"), "set the input format"},
		{"format unknown", w("FORMAT", "rar"), "input format"},
		{"format 7z", w("FORMAT", "7z"), "input format"},
		{"format with a space", w("FORMAT", "tar gz"), "input format"},
		{"format zip, dest tgz", w("FORMAT", "zip"), "does not match"},
		{"format tar, dest zip", w("FORMAT", "tar", "DEST", "{dir}/out.zip"), "does not match"},
		{"exclude bad bracket", w("EXCLUDE", "["), "input exclude"},
		{"exclude bad escape", w("EXCLUDE", `a\`), "input exclude"},
		{"exclude absolute", w("EXCLUDE", "/etc/*"), "input exclude"},
		{"exclude dot dot", w("EXCLUDE", "../*"), "input exclude"},
		{"exclude second line bad", w("EXCLUDE", "*.log\n[z-a"), "input exclude"},
		{"removeSources yes", w("REMOVESOURCES", "yes"), "input removeSources"},
		{"removeSources 1", w("REMOVESOURCES", "1"), "input removeSources"},
		{"removeSources with exclude", w("REMOVESOURCES", "true", "EXCLUDE", "*.log"), "does not go with exclude"},
		{"mode abc", w("MODE", "abc"), "input mode"},
		{"mode -1", w("MODE", "-1"), "input mode"},
		{"mode 999", w("MODE", "999"), "input mode"},
		{"mode 4755", w("MODE", "4755"), "input mode"},
		{"mode 0x1ff", w("MODE", "0x1ff"), "input mode"},
		{"mode 1.5", w("MODE", "1.5"), "input mode"},
		{"mode u+x", w("MODE", "u+x"), "input mode"},
		{"mode huge", w("MODE", strings.Repeat("7", 30)), "input mode"},
	}
	cases = append(cases, negtest.Inject("PATHS", base, "absolute path")...)
	cases = append(cases, negtest.Inject("DEST", base, "absolute path")...)
	cases = append(cases, negtest.Inject("FORMAT", base, "input format")...)
	cases = append(cases, negtest.Inject("MODE", base, "input mode")...)
	cases = append(cases, negtest.Inject("REMOVESOURCES", base, "input removeSources")...)
	for _, p := range negtest.Injections {
		if !strings.ContainsAny(p[1], "\n\x00") { // absolute, so the name itself is looked for and missing
			cases = append(cases, negtest.Case{Name: "PATHS absolute " + p[0], In: w("PATHS", "{dir}/"+p[1]), Want: "input paths names"})
		}
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		sandbox(t, dir)
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r)
			return r.Changed, nil, err
		}
	})
}
