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

// FuzzInputs: no panic; a check-only run or a failed run changes no file; a real run that changed something
// changes nothing the second time. Paths are kept inside the temp folder.
func FuzzInputs(f *testing.F) {
	for _, s := range [][7]string{
		{"app.j2", "app.conf", "x: 1", "{{ x }}\n", "", "", "false"},
		{"app.j2", "app.conf", `{"x": [1, 2]}`, "{% for i in x %}{{ i }}{% endfor %}", `\r\n`, "utf-16", "true"},
		{"app.j2", ".", "", "a", "", "", "false"},
		{"app.j2", "sub/", "", "a", "", "", "false"},
		{"app.j2", "a.conf", "vars: 1", "a", "", "", "false"},
		{"app.j2", "a.conf", "- a", "a", "", "", "false"},
		{"app.j2", "a.conf", "", "{% if %}", "", "", "false"},
		{"app.j2", "a.conf", "", "{{ nope }}", "LF", "latin-1", "false"},
		{"../app.j2", "a.conf", "", "a", "", "", "true"},
		{"x;echo INJECTED", "$(Write-Output INJECTED)", "`id`: 1", "a", "", "", "false"},
		{"-rf", "a\nb", "", "a", "", "", "false"},
		{"", "", "", "", "", "", "false"},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6] == "true")
	}
	f.Fuzz(func(t *testing.T, src, dest, variables, text, newline, encoding string, checkOnly bool) {
		for _, v := range []string{src, dest, variables, newline, encoding} {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold NUL")
			}
		}
		task.Out = io.Discard
		tmp := t.TempDir()
		put(t, filepath.Join(tmp, "repo", "app.j2"), text)
		if err := os.Mkdir(filepath.Join(tmp, "out"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Chdir(filepath.Join(tmp, "repo"))
		for _, p := range []string{src, dest} {
			if p = strings.TrimSpace(p); p != "" && (filepath.IsAbs(p) || filepath.VolumeName(p) != "" || p[0] == '\\' || p[0] == '/') {
				return // a relative path stays inside the working folder, <tmp>/repo
			}
		}
		in := map[string]string{"src": src, "dest": dest, "variables": variables, "newlineSequence": newline, "outputEncoding": encoding}
		for k, v := range in {
			t.Setenv("INPUT_"+task.EnvName(k), v)
		}
		before := checktest.Snapshot(tmp)
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r)
		if err != nil && r.Changed {
			t.Errorf("changed after the error %v", err)
		}
		if (err != nil || checkOnly) && checktest.Snapshot(tmp) != before {
			t.Errorf("a file changed (error %v, checkOnly %v)", err, checkOnly)
		}
		if err == nil && !checkOnly && r.Changed {
			r2 := &task.Run{}
			if err := run(r2); err != nil || r2.Changed {
				t.Errorf("second run: changed %v, err %v", r2.Changed, err)
			}
		}
	})
}
