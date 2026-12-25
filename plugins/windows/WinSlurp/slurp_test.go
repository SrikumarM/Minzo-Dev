// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// recorder wraps a system and records every call, by name and path.
type recorder struct {
	system
	calls   []string
	openErr error
}

func (r *recorder) Stat(p string) (os.FileInfo, error) {
	r.calls = append(r.calls, "stat "+p)
	return r.system.Stat(p)
}

func (r *recorder) Open(p string) (io.ReadCloser, error) {
	r.calls = append(r.calls, "open "+p)
	if r.openErr != nil {
		return nil, r.openErr
	}
	return r.system.Open(p)
}

// slurp runs the task with src set, and returns the error, the outputs and every line written.
func slurp(t *testing.T, sys system, src string) (error, map[string]string, string) {
	t.Helper()
	t.Setenv("INPUT_SRC", src)
	var buf bytes.Buffer
	task.Out = &buf
	t.Cleanup(func() { task.Out = os.Stdout })
	r := &task.Run{}
	err := run(r, sys)
	if r.Changed {
		t.Error("the run counts as changed")
	}
	out := map[string]string{}
	for _, line := range strings.Split(buf.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			name, value, _ := strings.Cut(rest, ";isOutput=true]")
			out[name] = value
		}
	}
	return err, out, buf.String()
}

func TestRead(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string]string{"empty": "", "text": "hello\r\nworld\n", "binary": "\x00\xff\x01]%;\n"} {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(data), 0o644)
		err, out, logs := slurp(t, osSystem{}, p)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, derr := base64.StdEncoding.DecodeString(out["content"])
		if derr != nil || string(got) != data || out["encoding"] != "base64" || out["source"] != p {
			t.Errorf("%s: outputs %q", name, out)
		}
		if data != "" && strings.Contains(logs, "world") {
			t.Errorf("%s: the content reached the log: %q", name, logs)
		}
	}
}

// TestSizeLimit: a file of exactly maxBytes gives a content line within the agent's line limit; one byte more fails.
func TestSizeLimit(t *testing.T) {
	dir := t.TempDir()
	at := filepath.Join(dir, "at")
	os.WriteFile(at, bytes.Repeat([]byte{0xfb}, maxBytes), 0o644)
	err, _, lines := slurp(t, osSystem{}, at)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(lines, "\n") {
		if strings.HasPrefix(line, linePrefix) && len(line) > lineMax {
			t.Errorf("the content line is %d bytes, over %d", len(line), lineMax)
		}
		if strings.HasPrefix(line, linePrefix) && len(line) < lineMax-3 {
			t.Errorf("the content line is %d bytes, so the limit wastes room", len(line))
		}
	}
	over := filepath.Join(dir, "over")
	os.WriteFile(over, bytes.Repeat([]byte{1}, maxBytes+1), 0o644)
	rec := &recorder{system: osSystem{}}
	err, out, _ := slurp(t, rec, over)
	if err == nil || !strings.Contains(err.Error(), "the input src") || !strings.Contains(err.Error(), "24534") {
		t.Errorf("one byte over: %v", err)
	}
	if len(out) != 0 || len(rec.calls) != 1 {
		t.Errorf("one byte over: outputs %q, calls %q; want no output and no open", out, rec.calls)
	}
}

// growing claims a small size, then gives more data than the limit when read.
type growing struct{ system }

func (growing) Open(string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(make([]byte, maxBytes+10))), nil
}

func TestGrowsWhileRead(t *testing.T) {
	p := filepath.Join(t.TempDir(), "small")
	os.WriteFile(p, []byte("x"), 0o644)
	err, out, _ := slurp(t, growing{osSystem{}}, p)
	if err == nil || !strings.Contains(err.Error(), "or more") || len(out) != 0 {
		t.Errorf("a file that grew: %v, outputs %q", err, out)
	}
}

func TestMissingFolderAndOpenError(t *testing.T) {
	dir := t.TempDir()
	if err, _, _ := slurp(t, osSystem{}, filepath.Join(dir, "nope")); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("missing: %v", err)
	}
	if err, _, _ := slurp(t, osSystem{}, dir); err == nil || !strings.Contains(err.Error(), "is a folder") {
		t.Errorf("folder: %v", err)
	}
	p := filepath.Join(dir, "locked")
	os.WriteFile(p, []byte("x"), 0o644)
	rec := &recorder{system: osSystem{}, openErr: errors.New("the file is in use")}
	if err, out, _ := slurp(t, rec, p); err == nil || !strings.Contains(err.Error(), "in use") || len(out) != 0 {
		t.Errorf("open error: %v, outputs %q", err, out)
	}
}

func TestLinkIsReadThrough(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	os.WriteFile(target, []byte("through"), 0o644)
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	err, out, _ := slurp(t, osSystem{}, link)
	if got, _ := base64.StdEncoding.DecodeString(out["content"]); err != nil || string(got) != "through" {
		t.Errorf("link: %v, %q", err, got)
	}
}
