// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// These tests run the real robocopy.exe, only between two folders under t.TempDir(). Each case runs twice:
// the second run must change nothing.

func tree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(root, name)
		if strings.HasSuffix(name, `\`) {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// realRun runs the task with the real robocopy; src and dst must be under base, a t.TempDir().
func realRun(t *testing.T, base, src, dst string, in map[string]string, checkOnly bool) (bool, string) {
	t.Helper()
	for _, p := range []string{src, dst} {
		if !strings.HasPrefix(strings.ToLower(p), strings.ToLower(base)+`\`) {
			t.Fatalf("%s is not under the test folder %s", p, base)
		}
	}
	var log strings.Builder
	task.Out = &log
	t.Setenv("INPUT_SOURCE", src)
	t.Setenv("INPUT_DESTINATION", dst)
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
	r := &task.Run{CheckOnly: checkOnly}
	if err := run(r, open()); err != nil {
		t.Fatalf("run: %v\n%s", err, log.String())
	}
	return r.Changed, log.String()
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestRealRobocopy(t *testing.T) {
	tests := []struct {
		name   string
		in     map[string]string
		src    map[string]string
		dst    map[string]string
		check  func(t *testing.T, dst string)
		change bool // what the first run reports
	}{
		{"new tree", nil, map[string]string{"a.txt": "a", `sub\b.txt`: "b", `empty\`: ""}, nil, func(t *testing.T, d string) {
			if !exists(filepath.Join(d, `sub\b.txt`)) || !exists(filepath.Join(d, "empty")) {
				t.Error("files or the empty folder not copied")
			}
		}, true},
		{"only an empty folder is new", nil, map[string]string{"a.txt": "a", `new\`: ""}, map[string]string{"a.txt": "a"}, func(t *testing.T, d string) {
			if !exists(filepath.Join(d, "new")) {
				t.Error("the empty folder was not created")
			}
		}, true},
		{"copy keeps extras", nil, map[string]string{"a.txt": "a"}, map[string]string{"a.txt": "a", "extra.txt": "x", `extradir\x.txt`: "x"}, func(t *testing.T, d string) {
			if !exists(filepath.Join(d, "extra.txt")) || !exists(filepath.Join(d, `extradir\x.txt`)) {
				t.Error("copy mode deleted an extra")
			}
		}, false},
		{"mirror deletes extras", map[string]string{"mode": "mirror"}, map[string]string{"a.txt": "a"}, map[string]string{"a.txt": "a", "extra.txt": "x", `extradir\x.txt`: "x"}, func(t *testing.T, d string) {
			if exists(filepath.Join(d, "extra.txt")) || exists(filepath.Join(d, "extradir")) || !exists(filepath.Join(d, "a.txt")) {
				t.Error("mirror did not delete the extras, or deleted a.txt")
			}
		}, true},
		{"mirror keeps an excluded file", map[string]string{"mode": "mirror", "excludeFiles": "*.keep"}, map[string]string{"a.txt": "a"},
			map[string]string{"a.txt": "a", "local.keep": "k"}, func(t *testing.T, d string) {
				if !exists(filepath.Join(d, "local.keep")) {
					t.Error("mirror deleted an excluded file")
				}
			}, false},
		{"excludes", map[string]string{"excludeFiles": "*.pdb", "excludeDirs": "obj"}, map[string]string{"a.dll": "a", "a.pdb": "p", `obj\x.txt`: "o"}, nil, func(t *testing.T, d string) {
			if !exists(filepath.Join(d, "a.dll")) || exists(filepath.Join(d, "a.pdb")) || exists(filepath.Join(d, "obj")) {
				t.Error("excludes not kept")
			}
		}, true},
		{"patterns", map[string]string{"files": "*.dll"}, map[string]string{"a.dll": "a", "b.txt": "b"}, nil, func(t *testing.T, d string) {
			if !exists(filepath.Join(d, "a.dll")) || exists(filepath.Join(d, "b.txt")) {
				t.Error("pattern not kept")
			}
		}, true},
		{"no recurse", map[string]string{"recurse": "false"}, map[string]string{"a.txt": "a", `sub\b.txt`: "b"}, nil, func(t *testing.T, d string) {
			if !exists(filepath.Join(d, "a.txt")) || exists(filepath.Join(d, "sub")) {
				t.Error("recurse false copied the subfolder")
			}
		}, true},
		{"multithread", map[string]string{"multithread": "4"}, map[string]string{"a.txt": "a", `sub\b.txt`: "b"}, nil, nil, true},
		{"changed file", nil, map[string]string{"a.txt": "new content"}, map[string]string{"a.txt": "old"}, func(t *testing.T, d string) {
			if b, _ := os.ReadFile(filepath.Join(d, "a.txt")); string(b) != "new content" {
				t.Errorf("a.txt holds %q", b)
			}
		}, true},
		{"non-ASCII name", nil, map[string]string{"café ü.txt": "c"}, nil, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := t.TempDir()
			src, dst := filepath.Join(base, "src"), filepath.Join(base, "dst")
			tree(t, src, tt.src)
			if err := os.MkdirAll(src, 0o755); err != nil {
				t.Fatal(err)
			}
			if tt.dst != nil {
				tree(t, dst, tt.dst)
			}
			// checkOnly first: reports what a real run would, and leaves the destination as it is.
			before := checktest.Snapshot(base)
			changed, log := realRun(t, base, src, dst, tt.in, true)
			if changed != tt.change || checktest.Snapshot(base) != before {
				t.Errorf("checkOnly: changed %v (want %v), or it changed a file\n%s", changed, tt.change, log)
			}
			changed, log = realRun(t, base, src, dst, tt.in, false)
			if changed != tt.change {
				t.Errorf("first run: changed %v, want %v\n%s", changed, tt.change, log)
			}
			if tt.name == "non-ASCII name" && !strings.Contains(log, "café ü.txt") {
				t.Errorf("the name is not logged as written:\n%s", log)
			}
			if tt.check != nil {
				tt.check(t, dst)
			}
			if changed, log = realRun(t, base, src, dst, tt.in, false); changed {
				t.Errorf("second run: changed, want no change\n%s", log)
			}
		})
	}
}

// TestRealMissingSource: robocopy is never started when the source is not there.
func TestRealMissingSource(t *testing.T) {
	base := t.TempDir()
	t.Setenv("INPUT_SOURCE", filepath.Join(base, "nope"))
	t.Setenv("INPUT_DESTINATION", filepath.Join(base, "dst"))
	task.Out = &strings.Builder{}
	if err := run(&task.Run{}, open()); err == nil || !strings.Contains(err.Error(), "no folder is there") {
		t.Errorf("err %v", err)
	}
	if exists(filepath.Join(base, "dst")) {
		t.Error("the destination was created")
	}
}
