// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

var inputNames = []string{"src", "dest", "remoteSrc", "delimiter", "regexp", "ignoreHidden", "backup", "mode", "owner", "group", "validate", "unsafeWrites", "attributes", "seuser", "serole", "setype", "selevel", "diff"}

// try runs the task with the inputs and returns the run, the log and the error.
func try(t *testing.T, in map[string]string, checkOnly bool) (*task.Run, string, error) {
	t.Helper()
	var out bytes.Buffer
	task.Out = &out
	for _, k := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	return r, out.String(), err
}

// twice runs the task: the first run must change, the second must not.
func twice(t *testing.T, in map[string]string) string {
	t.Helper()
	r, log, err := try(t, in, false)
	if err != nil || !r.Changed {
		t.Fatalf("first run: changed %v, error %v\n%s", r.Changed, err, log)
	}
	if r, log2, err := try(t, in, false); err != nil || r.Changed {
		t.Fatalf("second run: changed %v, error %v\n%s", r.Changed, err, log2)
	}
	return log
}

func fragments(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, data := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func linuxOnly(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux only")
	}
}

func TestAssemble(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	fragments(t, dir+"/frag", map[string]string{"20-b": "b", "10-a": "a\n", "9-c": "c\n", ".h": "hidden\n", "sub/x": "no\n"})
	twice(t, map[string]string{"src": dir + "/frag", "dest": dir + "/out"})
	if got := read(t, dir+"/out"); got != "hidden\na\nb\nc\n" {
		t.Errorf("assembled %q", got)
	}
	twice(t, map[string]string{"src": dir + "/frag", "dest": dir + "/d", "delimiter": `# --`, "ignoreHidden": "true"})
	if got := read(t, dir+"/d"); got != "a\n# --\nb\n# --\nc\n" {
		t.Errorf("with delimiter %q", got)
	}
	twice(t, map[string]string{"src": dir + "/frag", "dest": dir + "/e", "delimiter": `\n`, "regexp": "^[0-9]+-[ab]$"})
	if got := read(t, dir+"/e"); got != "a\n\nb" {
		t.Errorf("with regexp %q", got)
	}
	// A new fragment changes the file once.
	fragments(t, dir+"/frag", map[string]string{"99-d": "d\n"})
	r, _, err := try(t, map[string]string{"src": dir + "/frag", "dest": dir + "/out", "backup": "true", "mode": "0600"}, false)
	if err != nil || !r.Changed || read(t, dir+"/out") != "hidden\na\nb\nc\nd\n" {
		t.Fatalf("changed %v, error %v", r.Changed, err)
	}
	if fi, _ := os.Stat(dir + "/out"); fi.Mode()&fs.ModePerm != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	if m, _ := filepath.Glob(dir + "/out.*~"); len(m) != 1 || read(t, m[0]) != "hidden\na\nb\nc\n" {
		t.Errorf("backup %v", m)
	}
}

func TestEmptyFolderAndRelativeSrc(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	os.MkdirAll(dir+"/repo/conf.d", 0o755)
	t.Chdir(dir + "/repo")
	twice(t, map[string]string{"src": "conf.d", "dest": dir + "/empty", "remoteSrc": "false"})
	if read(t, dir+"/empty") != "" {
		t.Error("not empty")
	}
	if _, _, err := try(t, map[string]string{"src": "conf.d", "dest": dir + "/x"}, false); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Errorf("relative src with remoteSrc left true: %v", err)
	}
}

func TestCheckOnlyAndDiff(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	fragments(t, dir+"/f", map[string]string{"a": "one\n", "b": "two\n"})
	fragments(t, dir, map[string]string{"out": "one\n"})
	r, log, err := try(t, map[string]string{"src": dir + "/f", "dest": dir + "/out", "diff": "true"}, true)
	if err != nil || !r.Changed || !strings.Contains(log, "+two") || !strings.Contains(log, "Would ") || read(t, dir+"/out") != "one\n" {
		t.Errorf("changed %v, error %v\n%s", r.Changed, err, log)
	}
}

func TestValidate(t *testing.T) {
	linuxOnly(t)
	dir := t.TempDir()
	fragments(t, dir+"/f", map[string]string{"a": "ok\n"})
	twice(t, map[string]string{"src": dir + "/f", "dest": dir + "/good", "validate": "grep -q ok %s"})
	fragments(t, dir, map[string]string{"bad": "keep\n"})
	if r, _, err := try(t, map[string]string{"src": dir + "/f", "dest": dir + "/bad", "validate": "grep -q nothere %s"}, false); err == nil || r.Changed || read(t, dir+"/bad") != "keep\n" {
		t.Errorf("failed validate: %v %v", r.Changed, err)
	}
}

func TestUnescape(t *testing.T) {
	for in, want := range map[string]string{`a\nb`: "a\nb", `\t\r\\`: "\t\r\\", `\x41`: "A", `\q`: `\q`, `x\`: `x\`} {
		if got, err := unescape(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{`\x`, `\x4`, `\xzz`} {
		if _, err := unescape(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
