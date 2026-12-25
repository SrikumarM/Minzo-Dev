// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// try runs the task with src and returns the outputs it set, every output line, and its error.
func try(t *testing.T, src string) (map[string]string, []string, error) {
	t.Helper()
	var out bytes.Buffer
	task.Out = &out
	t.Setenv("INPUT_SRC", src)
	r := &task.Run{}
	err := run(r)
	if r.Changed {
		t.Fatal("the run reported a change")
	}
	got := map[string]string{}
	var lines []string
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			got[k] = v
			lines = append(lines, line)
		}
	}
	if err != nil && len(got) != 0 {
		t.Fatalf("a failed run set outputs: %v", got)
	}
	return got, lines, err
}

func TestRead(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	data := []byte("hello\x00\xff;]%\n")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, _, err := try(t, p)
	if err != nil {
		t.Fatal(err)
	}
	if got["source"] != task.Escape(p) || got["encoding"] != "base64" || got["content"] != base64.StdEncoding.EncodeToString(data) {
		t.Fatalf("outputs %v", got)
	}
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _, err = try(t, p); err != nil || got["content"] != "" {
		t.Fatalf("empty file: %v %v", got, err)
	}
}

// The largest file fits one logging command line, and one byte more is refused before anything is set.
func TestLimit(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, bytes.Repeat([]byte{0xfb}, maxRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	_, lines, err := try(t, p)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lines {
		if len(l) > lineMax {
			t.Fatalf("a line of %d bytes, over %d", len(l), lineMax)
		}
	}
	if len(lines[len(lines)-1]) <= lineMax-4 {
		t.Fatalf("the limit leaves room for 3 more bytes: line %d", len(lines[len(lines)-1]))
	}
	if err := os.WriteFile(p, bytes.Repeat([]byte{1}, maxRaw+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := try(t, p); err == nil || !strings.Contains(err.Error(), "LinuxFetch") {
		t.Fatalf("error %v, want the size refusal", err)
	}
	yaml, err := os.ReadFile("task.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(yaml), strconv.Itoa(maxRaw)+" bytes") {
		t.Fatalf("task.yaml does not name the limit %d", maxRaw)
	}
}

func TestNotAFile(t *testing.T) {
	dir := t.TempDir()
	for src, want := range map[string]string{dir: "not a regular file", filepath.Join(dir, "nope"): "does not exist"} {
		if _, _, err := try(t, src); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want %q", src, err, want)
		}
	}
}

func TestLink(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("f", filepath.Join(dir, "l")); err != nil {
		t.Skip("no links here:", err)
	}
	got, _, err := try(t, filepath.Join(dir, "l"))
	if err != nil || got["content"] != "eA==" {
		t.Fatalf("%v %v", got, err)
	}
}

func TestUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("root, or Windows, reads a mode 000 file")
	}
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte("x"), 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := try(t, p); err == nil || !strings.Contains(err.Error(), "needs root") {
		t.Fatalf("error %v, want needs root", err)
	}
}
