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

// FuzzInputs: no panic; a check-only run changes no file and sets no attribute; a run that reports no change
// changes no file. The path is kept inside a temp folder, where the checks refuse a .. segment.
func FuzzInputs(f *testing.F) {
	for _, s := range [][4]string{
		{"f.txt", "", "true", ""},
		{"d", "directory", "", "true"},
		{"new/x.txt", "touch", "false", "false"},
		{"d", "absent", "", ""},
		{"f.txt", "absent", "true", ""},
		{"d/sub/../../f.txt", "absent", "", ""},
		{"nope.txt", "file", "", "true"},
		{"CON", "touch", "yes", "1"},
		{"a|b:c", "link", "", ""},
		{"x;echo INJECTED", "touch", "", ""},
	} {
		f.Add(s[0], s[1], s[2], s[3], false)
	}
	f.Fuzz(func(t *testing.T, rel, state, readonly, hidden string, checkOnly bool) {
		task.Out = io.Discard
		tmp := t.TempDir()
		os.WriteFile(filepath.Join(tmp, "f.txt"), []byte("x"), 0o644)
		os.MkdirAll(filepath.Join(tmp, "d", "sub"), 0o755)
		os.WriteFile(filepath.Join(tmp, "d", "sub", "g.txt"), []byte("y"), 0o644)
		t.Chdir(tmp)
		// Not filepath.Join, which would clean away the .. segments the checks must see.
		in := map[string]string{"path": tmp + string(os.PathSeparator) + rel, "state": state, "readonly": readonly, "hidden": hidden}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+task.EnvName(k), v)
		}
		before := checktest.Snapshot(tmp)
		fa := recAttrs{fakeAttrs{}, new([]string)}
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fa)
		changed := checktest.Snapshot(tmp) != before
		if checkOnly && (changed || len(*fa.calls) > 0) {
			t.Fatalf("a check-only run changed files %v or made the calls %q", changed, *fa.calls)
		}
		if !r.Changed && changed {
			t.Fatalf("a run that reported no change changed a file (err %v)", err)
		}
	})
}
