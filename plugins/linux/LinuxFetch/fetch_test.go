// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

type env struct {
	t     *testing.T
	stage string // the staging folder
	src   string // a 0640 file holding "data"
}

func setup(t *testing.T) env {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the paths are Linux paths")
	}
	e := env{t, t.TempDir(), filepath.Join(t.TempDir(), "app.log")}
	t.Setenv("BUILD_ARTIFACTSTAGINGDIRECTORY", e.stage)
	e.write("data")
	return e
}

func (e env) write(s string) {
	e.t.Helper()
	if err := os.WriteFile(e.src, []byte(s), 0o640); err != nil {
		e.t.Fatal(err)
	}
}

// try runs the task with the inputs given as pairs and returns changed, the outputs and the error.
func (e env) try(checkOnly bool, kv ...string) (bool, map[string]string, error) {
	e.t.Helper()
	var out bytes.Buffer
	task.Out = &out
	for _, k := range []string{"SRC", "DEST", "FLAT", "FAILONMISSING", "VALIDATECHECKSUM"} {
		e.t.Setenv("INPUT_"+k, "")
	}
	e.t.Setenv("INPUT_SRC", e.src)
	for i := 0; i < len(kv); i += 2 {
		e.t.Setenv("INPUT_"+kv[i], kv[i+1])
	}
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	got := map[string]string{}
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			got[k] = unescape(v)
		}
	}
	if err != nil && len(got) != 0 {
		e.t.Fatalf("a failed run set outputs: %v", got)
	}
	return r.Changed, got, err
}

// unescape decodes a logging command value, as the agent does.
var unescape = strings.NewReplacer("%3B", ";", "%5D", "]", "%0D", "\r", "%0A", "\n", "%25", "%").Replace

func sha(s string) string { h := sha1.Sum([]byte(s)); return hex.EncodeToString(h[:]) }

func TestFlatLayouts(t *testing.T) {
	e := setup(t)
	host, _ := os.Hostname()
	for dest, want := range map[string]string{
		"logs/":                          "logs/app.log",
		"logs/copy.txt":                  "logs/copy.txt",
		".":                              "app.log",
		e.stage:                          "app.log",
		filepath.Join(e.stage, "a", "b"): "a/b",
	} {
		if err := os.RemoveAll(e.stage); err != nil || os.Mkdir(e.stage, 0o755) != nil {
			t.Fatal(err)
		}
		changed, got, err := e.try(false, "DEST", dest, "FLAT", "true")
		if err != nil || !changed || got["dest"] != filepath.Join(e.stage, want) {
			t.Fatalf("%s: changed %v, outputs %v, err %v", dest, changed, got, err)
		}
		if got["checksum"] != sha("data") || got["remoteChecksum"] != sha("data") {
			t.Fatalf("%s: checksums %v", dest, got)
		}
	}
	changed, got, err := e.try(false, "DEST", "logs")
	want := filepath.Join(e.stage, "logs", host, strings.TrimPrefix(e.src, "/"))
	if err != nil || !changed || got["dest"] != want {
		t.Fatalf("not flat: changed %v, dest %s, want %s, err %v", changed, got["dest"], want, err)
	}
}

func TestIdempotent(t *testing.T) {
	e := setup(t)
	if changed, _, err := e.try(false, "DEST", "x/", "FLAT", "true"); err != nil || !changed {
		t.Fatal(changed, err)
	}
	target := filepath.Join(e.stage, "x", "app.log")
	fi, err := os.Stat(target)
	if err != nil || fi.Mode().Perm() != 0o640 {
		t.Fatalf("copy %v %v", fi, err)
	}
	if changed, _, err := e.try(false, "DEST", "x/", "FLAT", "true"); err != nil || changed {
		t.Fatalf("second run: changed %v, err %v", changed, err)
	}
	e.write("new")
	changed, got, err := e.try(true, "DEST", "x/", "FLAT", "true")
	if err != nil || !changed || got["checksum"] != sha("data") || got["remoteChecksum"] != sha("new") {
		t.Fatalf("checkOnly: changed %v, outputs %v, err %v", changed, got, err)
	}
	if b, _ := os.ReadFile(target); string(b) != "data" {
		t.Fatal("checkOnly wrote the copy")
	}
	if changed, _, err := e.try(false, "DEST", "x/", "FLAT", "true"); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if b, _ := os.ReadFile(target); string(b) != "new" {
		t.Fatal("the copy was not updated")
	}
	if left, _ := filepath.Glob(filepath.Join(e.stage, "x", ".mz-fetch-*")); len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

// A link at the target is replaced, never written through.
func TestLinkAtTarget(t *testing.T) {
	e := setup(t)
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(e.stage, "c")); err != nil {
		t.Fatal(err)
	}
	if changed, _, err := e.try(false, "DEST", "c", "FLAT", "true"); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if b, _ := os.ReadFile(outside); string(b) != "keep" {
		t.Fatal("wrote through the link")
	}
}

func TestMissing(t *testing.T) {
	e := setup(t)
	e.src = filepath.Join(e.stage, "nope")
	if _, _, err := e.try(false, "DEST", "x"); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("error %v", err)
	}
	changed, got, err := e.try(false, "DEST", "x", "FAILONMISSING", "false")
	if err != nil || changed || got["dest"] != "" || len(got) != 3 {
		t.Fatalf("changed %v, outputs %v, err %v", changed, got, err)
	}
	if entries, _ := os.ReadDir(e.stage); len(entries) != 0 {
		t.Fatal("something was written")
	}
}

func TestUnreadable(t *testing.T) {
	e := setup(t)
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode 000 file")
	}
	if err := os.Chmod(e.src, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.try(false, "DEST", "x"); err == nil || !strings.Contains(err.Error(), "needs root") {
		t.Fatalf("error %v", err)
	}
	if changed, _, err := e.try(false, "DEST", "x", "FAILONMISSING", "false"); err != nil || changed {
		t.Fatal(changed, err)
	}
}

func TestNotAFile(t *testing.T) {
	e := setup(t)
	e.src = t.TempDir()
	if _, _, err := e.try(false, "DEST", "x", "FAILONMISSING", "false"); err == nil || !strings.Contains(err.Error(), "is a folder") {
		t.Fatalf("error %v", err)
	}
	e.src = "/dev/null"
	if _, _, err := e.try(false, "DEST", "x"); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("error %v", err)
	}
}

func TestTargetIsFolder(t *testing.T) {
	e := setup(t)
	if err := os.Mkdir(filepath.Join(e.stage, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.try(false, "DEST", "d", "FLAT", "true"); err == nil || !strings.Contains(err.Error(), "end dest with /") {
		t.Fatalf("error %v", err)
	}
}

func TestValidateChecksum(t *testing.T) {
	e := setup(t)
	real := hashFile
	defer func() { hashFile = real }()
	hashFile = func(p string) (string, error) {
		if strings.HasPrefix(p, e.stage) {
			return sha("other"), nil
		}
		return real(p)
	}
	changed, _, err := e.try(false, "DEST", "v", "FLAT", "true")
	if err == nil || !strings.Contains(err.Error(), "changed while it was copied") || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	changed, got, err := e.try(false, "DEST", "w", "FLAT", "true", "VALIDATECHECKSUM", "false")
	if err != nil || !changed || got["checksum"] != sha("other") {
		t.Fatalf("changed %v, outputs %v, err %v", changed, got, err)
	}
}

func TestNoStagingFolder(t *testing.T) {
	e := setup(t)
	t.Setenv("BUILD_ARTIFACTSTAGINGDIRECTORY", "")
	if _, _, err := e.try(false, "DEST", "x"); err == nil || !strings.Contains(err.Error(), "BUILD_ARTIFACTSTAGINGDIRECTORY") {
		t.Fatalf("error %v", err)
	}
}

// A link inside the staging folder cannot carry the copy out of it.
func TestLinkOutOfStage(t *testing.T) {
	e := setup(t)
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(e.stage, "out")); err != nil {
		t.Fatal(err)
	}
	for _, checkOnly := range []bool{true, false} {
		changed, _, err := e.try(checkOnly, "DEST", "out/", "FLAT", "true")
		if err == nil || !strings.Contains(err.Error(), "outside the staging folder") || changed {
			t.Fatalf("checkOnly %v: changed %v, error %v", checkOnly, changed, err)
		}
	}
	if ents, _ := os.ReadDir(elsewhere); len(ents) != 0 {
		t.Fatalf("written through the link: %v", ents)
	}
}
