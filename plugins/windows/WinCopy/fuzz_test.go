// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// FuzzInputs: a check-only run never changes a file, a real run never changes one without saying so, and a
// real run that worked changes nothing the second time. Paths are kept inside the temp folder.
func FuzzInputs(f *testing.F) {
	for _, s := range [][7]string{
		{"app.conf", "out/app.conf", "", "", "", "", ""},
		{"site", "out", "", "true", "false", "", "false"},
		{"site/", "out/x/", "", "", "", "", ""},
		{"", "out/c.txt", "a\nb\n", "true", "", "", ""},
		{"app.conf", "out/", "x", "", "", "", ""},
		{"../app.conf", "out", "", "", "", "", ""},
		{"site", "repo/site/css", "", "", "", "", ""},
		{"app.conf/", "out/a", "", "", "", "yes", ""},
		{"/repo/app.conf", "out/b", "", "", "", "true", ""},
		{"x;echo INJECTED", "out/$(echo INJECTED)", "", "", "", "", ""},
		{"-rf", "out/a\nb", "", "", "1", "", ""},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6])
	}
	f.Fuzz(func(t *testing.T, src, dest, content, backup, force, remoteSrc, localFollow string) {
		for _, v := range []string{src, dest, content, backup, force, remoteSrc, localFollow} {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold NUL")
			}
		}
		tmp := tree(t)
		t.Chdir(filepath.Join(tmp, "repo"))
		if strings.HasPrefix(src, "/") || strings.HasPrefix(src, `\`) {
			src = tmp + src // an absolute source stays in the temp folder too
		}
		if dest != "" {
			dest = tmp + string(filepath.Separator) + dest
		}
		for k, v := range map[string]string{"src": src, "dest": dest, "content": content, "backup": backup,
			"force": force, "remoteSrc": remoteSrc, "localFollow": localFollow} {
			t.Setenv("INPUT_"+task.EnvName(k), v)
		}
		task.Out = io.Discard

		before := checktest.Snapshot(tmp)
		r := &task.Run{CheckOnly: true}
		run(r)
		if checktest.Snapshot(tmp) != before {
			t.Fatal("a check-only run changed a file")
		}
		r = &task.Run{}
		err := run(r)
		if !r.Changed && checktest.Snapshot(tmp) != before {
			t.Fatalf("a run that reported no change changed a file (err %v)", err)
		}
		if err == nil {
			r = &task.Run{}
			if err := run(r); err != nil || r.Changed {
				t.Fatalf("second run: changed %v, err %v", r.Changed, err)
			}
		}
	})
}
