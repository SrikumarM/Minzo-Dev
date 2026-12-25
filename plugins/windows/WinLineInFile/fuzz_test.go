// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// fuzzInputs are the inputs FuzzInputs sets, in the order of its string arguments.
var fuzzInputs = []string{"path", "line", "regexp", "state", "insertAfter", "insertBefore", "newline", "create", "backup",
	"backrefs", "validate", "encoding"}

// FuzzInputs: no panic; a check-only run changes no file, adds no attribute and runs no validate command; a run
// that reports no change changes no file. The path is kept inside a temp folder, where the checks refuse a ..
// segment, and the validate command is a fake that runs nothing.
func FuzzInputs(f *testing.F) {
	for _, s := range [][12]string{
		{"conf.txt", "c=3", "", "", "", "", "", "", "", "", "", ""},
		{"conf.txt", "a=9", "^a=", "present", "", "", "unix", "", "true", "", "checker %s", ""},
		{"conf.txt", "x=$1", `^(b)=`, "", "", "^a", "windows", "", "", "true", "", "auto"},
		{"conf.txt", "", "=", "absent", "", "", "", "", "", "", "", ""},
		{"u16.txt", "b", "", "", "EOF", "", "", "", "", "", "", "utf-16le"},
		{"u16.txt", "b", "", "", "", "", "", "", "", "", "", "utf-8"},
		{"new.txt", "first", "", "", "", "BOF", "", "true", "", "", "", "utf-16be"},
		{"lf.txt", "c", "", "", "(a", "[b", "mac", "yes", "1", "maybe", "-x %s", "latin1"},
		{"sub/../conf.txt", "c\nd", "", "gone", "a", "b", "", "", "", "", "%s x", ""},
		{"x;echo INJECTED", "$(Write-Output INJECTED)", "", "", "", "", "", "true", "", "", "", ""},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7], s[8], s[9], s[10], s[11], uint8(0), false)
	}
	f.Fuzz(func(t *testing.T, rel, line, re, state, after, before, newline, create, backup, backrefs, validate, encoding string,
		attr uint8, checkOnly bool) {
		task.Out = io.Discard
		tmp := t.TempDir()
		os.WriteFile(filepath.Join(tmp, "conf.txt"), []byte("a=1\r\nb=2\r\n"), 0o644)
		os.WriteFile(filepath.Join(tmp, "lf.txt"), []byte("a\nb"), 0o644)
		os.WriteFile(filepath.Join(tmp, "u16.txt"), []byte{0xFF, 0xFE, 'a', 0, '\r', 0, '\n', 0}, 0o644)
		os.Mkdir(filepath.Join(tmp, "sub"), 0o755)
		t.Chdir(tmp)
		// Not filepath.Join, which would clean away the .. segments the checks must see.
		path := tmp + string(os.PathSeparator) + rel
		for i, v := range []string{path, line, re, state, after, before, newline, create, backup, backrefs, validate, encoding} {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+task.EnvName(fuzzInputs[i]), v)
		}
		var ran []string
		runValidate = func(argv []string) error { ran = append(ran, strings.Join(argv, " ")); return nil }
		defer func() { runValidate = realValidate }()
		fa := newFake()
		fa.m[strings.TrimSpace(path)] = uint32(attr) & (readOnly | hidden | system)
		snap := checktest.Snapshot(tmp)
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fa)
		changed := checktest.Snapshot(tmp) != snap
		if checkOnly && (changed || len(fa.adds) > 0 || len(ran) > 0) {
			t.Fatalf("a check-only run changed files %v, added attributes %v or validated %q", changed, fa.adds, ran)
		}
		if !r.Changed && (changed || len(fa.adds) > 0) {
			t.Fatalf("a run that reported no change changed files %v or added attributes %v (err %v)", changed, fa.adds, err)
		}
	})
}
