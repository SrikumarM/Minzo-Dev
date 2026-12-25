// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// try runs the task with the inputs given as pairs and returns whether it changed, the path output and the log.
func try(t *testing.T, checkOnly bool, kv ...string) (bool, string, string, error) {
	t.Helper()
	var out bytes.Buffer
	task.Out = &out
	for _, k := range []string{"STATE", "PATH", "PREFIX", "SUFFIX"} {
		t.Setenv("INPUT_"+k, "")
	}
	for i := 0; i < len(kv); i += 2 {
		t.Setenv("INPUT_"+kv[i], kv[i+1])
	}
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	path := ""
	for _, line := range strings.Split(out.String(), "\n") {
		if v, ok := strings.CutPrefix(line, "##mz[task.setvariable variable=path;isOutput=true]"); ok {
			path = unescape(v)
		}
	}
	return r.Changed, path, out.String(), err
}

// unescape decodes a logging command value, as the agent does.
var unescape = strings.NewReplacer("%3B", ";", "%5D", "]", "%0D", "\r", "%0A", "\n", "%25", "%").Replace

func entries(t *testing.T, dir string) []os.DirEntry {
	t.Helper()
	e, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestFile(t *testing.T) {
	dir := t.TempDir()
	changed, p, _, err := try(t, false, "PATH", dir, "PREFIX", "app-", "SUFFIX", ".conf")
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(p)
	if filepath.Dir(p) != dir || !strings.HasPrefix(name, "app-") || !strings.HasSuffix(name, ".conf") || len(name) <= len("app-.conf") {
		t.Fatalf("path %s", p)
	}
	if !fi.Mode().IsRegular() || fi.Size() != 0 || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v size %d", fi.Mode(), fi.Size())
	}
	// A second run makes another one: creating is a change by nature.
	changed, p2, _, err := try(t, false, "PATH", dir, "PREFIX", "app-", "SUFFIX", ".conf")
	if err != nil || !changed || p2 == p || len(entries(t, dir)) != 2 {
		t.Fatalf("second run: changed %v, path %s, err %v", changed, p2, err)
	}
}

func TestDirectory(t *testing.T) {
	dir := t.TempDir()
	changed, p, _, err := try(t, false, "PATH", dir, "STATE", "Directory")
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	if !fi.IsDir() || !strings.HasPrefix(filepath.Base(p), "mz.") || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o700 {
		t.Fatalf("path %s mode %v", p, fi.Mode())
	}
}

func TestDefaultPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("TMP", dir) // Windows
	_, p, _, err := try(t, false)
	if err != nil || filepath.Dir(p) != filepath.Clean(dir) {
		t.Fatalf("path %s, err %v", p, err)
	}
}

func TestCheckOnly(t *testing.T) {
	dir := t.TempDir()
	changed, p, log, err := try(t, true, "PATH", dir, "STATE", "directory")
	if err != nil || !changed || p != "" || !strings.Contains(log, "Would create a temporary folder") {
		t.Fatalf("changed %v, path %q, err %v, log %s", changed, p, err, log)
	}
	if len(entries(t, dir)) != 0 {
		t.Fatal("checkOnly created something")
	}
}

func TestNotWritable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("root, or Windows, writes a mode 0500 folder")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	changed, _, _, err := try(t, false, "PATH", dir)
	if err == nil || !strings.Contains(err.Error(), "needs root") || changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
}

// A folder the agent cannot write fails before the change is recorded, so changed stays false; checkOnly still
// says what a run would do. This one runs as root too, as writable is replaced.
func TestNotWritableIsNoChange(t *testing.T) {
	defer func(old func(string) bool) { writable = old }(writable)
	writable = func(string) bool { return false }
	dir := t.TempDir()
	changed, p, _, err := try(t, false, "PATH", dir)
	if err == nil || !strings.Contains(err.Error(), "needs root") || changed || p != "" || len(entries(t, dir)) != 0 {
		t.Fatalf("changed %v, path %q, err %v", changed, p, err)
	}
	if changed, _, _, err := try(t, true, "PATH", dir); err != nil || !changed {
		t.Fatalf("checkOnly: changed %v, err %v", changed, err)
	}
}
