// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fakeAttrs keeps attributes in memory and records each Add.
type fakeAttrs struct {
	m    map[string]uint32
	adds []uint32
}

func (f *fakeAttrs) Get(p string) (uint32, error) { return f.m[p], nil }
func (f *fakeAttrs) Add(p string, bits uint32) error {
	f.m[p] |= bits
	f.adds = append(f.adds, bits)
	return nil
}

func newFake() *fakeAttrs { return &fakeAttrs{m: map[string]uint32{}} }

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, before string
		inputs       map[string]string
		after        string
	}{
		{"replace the last match", "a\r\nPort 22\r\nPort 23\r\n", map[string]string{"LINE": "Port 2222", "REGEXP": "^#?Port "}, "a\r\nPort 22\r\nPort 2222\r\n"},
		{"line present already", "a\r\nb\r\n", map[string]string{"LINE": "b"}, "a\r\nb\r\n"},
		{"append keeps crlf and no final newline", "a\r\nb", map[string]string{"LINE": "c"}, "a\r\nb\r\nc"},
		{"lf kept", "a\nb\n", map[string]string{"LINE": "c"}, "a\nb\nc\n"},
		{"bom kept", "\xEF\xBB\xBFa\r\n", map[string]string{"LINE": "b"}, "\xEF\xBB\xBFa\r\nb\r\n"},
		{"utf-8 text kept", "名前=1\r\n", map[string]string{"LINE": "名前=2", "REGEXP": "^名前="}, "名前=2\r\n"},
		{"insert after", "[s]\r\nk=1\r\n[t]\r\n", map[string]string{"LINE": "k=2", "INSERTAFTER": `^\[s\]`}, "[s]\r\nk=2\r\nk=1\r\n[t]\r\n"},
		{"insert at the top", "a\r\n", map[string]string{"LINE": "x", "INSERTBEFORE": "BOF"}, "x\r\na\r\n"},
		{"indent kept", "a\r\n", map[string]string{"LINE": "    x"}, "a\r\n    x\r\n"},
		{"absent by regexp", "a\r\nx=1\r\nx=2\r\n", map[string]string{"STATE": "absent", "REGEXP": "^x="}, "a\r\n"},
		{"absent by line", "a\r\nb\r\na\r\n", map[string]string{"STATE": "absent", "LINE": "a"}, "b\r\n"},
		{"create gets crlf", "", map[string]string{"LINE": "x", "CREATE": "true"}, "x\r\n"},
		{"empty file gets crlf", "", map[string]string{"LINE": "x"}, "x\r\n"},
		{"one line without newline gets crlf", "a", map[string]string{"LINE": "b"}, "a\r\nb"},
		{"newline windows converts", "a\nb\n", map[string]string{"LINE": "b", "NEWLINE": "windows"}, "a\r\nb\r\n"},
		{"newline unix converts", "a\r\nb\r\n", map[string]string{"LINE": "c", "NEWLINE": "unix"}, "a\nb\nc\n"},
		{"mixed endings kept when nothing changes", "a\r\nb\nc\r\n", map[string]string{"LINE": "b"}, "a\r\nb\nc\r\n"},
		{"mixed endings: a CRLF line is found", "a\nb\r\n", map[string]string{"LINE": "b", "STATE": "absent"}, "a\n"},
		{"newline windows converts a mixed file", "a\r\nb\n", map[string]string{"LINE": "b", "NEWLINE": "windows"}, "a\r\nb\r\n"},
		{"newline unix on a new file", "", map[string]string{"LINE": "x", "CREATE": "true", "NEWLINE": "unix"}, "x\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "app.config")
			if tt.inputs["CREATE"] == "" {
				os.WriteFile(p, []byte(tt.before), 0o644)
			}
			t.Setenv("INPUT_PATH", p)
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			want := tt.after != tt.before
			f := newFake()

			r := &task.Run{CheckOnly: true}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(p); string(b) != tt.before || r.Changed != want {
				t.Fatalf("checkOnly wrote %q, changed %v", b, r.Changed)
			}
			r = &task.Run{}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(p); string(b) != tt.after || r.Changed != want {
				t.Errorf("file %q changed %v, want %q %v", b, r.Changed, tt.after, want)
			}
			r = &task.Run{}
			if err := run(r, f); err != nil || r.Changed {
				t.Errorf("second run changed %v, %v", r.Changed, err)
			}
		})
	}
}

func TestAttributes(t *testing.T) {
	task.Out = io.Discard
	p := filepath.Join(t.TempDir(), "app.config")
	os.WriteFile(p, []byte("a\r\n"), 0o644)
	t.Setenv("INPUT_PATH", p)
	t.Setenv("INPUT_LINE", "a")
	f := newFake()
	f.m[p] = readOnly | 0x20
	if err := run(&task.Run{}, f); err != nil {
		t.Errorf("a read-only file that needs no change fails: %v", err)
	}
	t.Setenv("INPUT_LINE", "b")
	if r := (&task.Run{CheckOnly: true}); run(r, f) != nil || !r.Changed {
		t.Errorf("checkOnly on a read-only file: changed %v, want a warning and true", r.Changed)
	}
	if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("err %v, want read-only", err)
	}
	f.m[p] = hidden | system | 0x20
	if err := run(&task.Run{CheckOnly: true}, f); err != nil || len(f.adds) != 0 {
		t.Errorf("checkOnly: %v, adds %v", err, f.adds)
	}
	if err := run(&task.Run{}, f); err != nil || len(f.adds) != 1 || f.adds[0] != hidden|system {
		t.Errorf("hidden and system not put back: %v, adds %v", err, f.adds)
	}
}

func TestUTF16Untouched(t *testing.T) {
	task.Out = io.Discard
	for name, data := range map[string]string{"le": "\xFF\xFEa\x00\r\x00\n\x00", "be": "\xFE\xFF\x00a", "no bom": "a\x00\r\x00\n\x00"} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "u.txt")
			os.WriteFile(p, []byte(data), 0o644)
			t.Setenv("INPUT_PATH", p)
			t.Setenv("INPUT_LINE", "b")
			if err := run(&task.Run{}, newFake()); err == nil || !strings.Contains(err.Error(), "UTF-16") {
				t.Errorf("err %v", err)
			}
			if b, _ := os.ReadFile(p); string(b) != data {
				t.Errorf("file changed to %q", b)
			}
		})
	}
}

func TestBackup(t *testing.T) {
	task.Out = io.Discard
	p := filepath.Join(t.TempDir(), "app.config")
	os.WriteFile(p, []byte("a\r\n"), 0o644)
	t.Setenv("INPUT_PATH", p)
	t.Setenv("INPUT_LINE", "b")
	t.Setenv("INPUT_BACKUP", "true")
	if err := run(&task.Run{}, newFake()); err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(p + ".*~")
	if len(matches) != 1 {
		t.Fatalf("backups %v", matches)
	}
	if b, _ := os.ReadFile(matches[0]); string(b) != "a\r\n" {
		t.Errorf("backup holds %q", b)
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "f"), []byte("a\r\n"), 0o644)
	tests := []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"path required", map[string]string{"LINE": "x"}, "path is required"},
		{"line required", map[string]string{"PATH": "f"}, "line is required"},
		{"absent needs something", map[string]string{"PATH": "f", "STATE": "absent"}, "line or regexp"},
		{"missing file", map[string]string{"PATH": "nope", "LINE": "x"}, "does not exist"},
		{"bad regexp", map[string]string{"PATH": "f", "LINE": "x", "REGEXP": "("}, "not a valid"},
		{"both positions", map[string]string{"PATH": "f", "LINE": "x", "INSERTAFTER": "a", "INSERTBEFORE": "b"}, "not both"},
		{"bad state", map[string]string{"PATH": "f", "LINE": "x", "STATE": "gone"}, "not one of"},
		{"bad newline", map[string]string{"PATH": "f", "LINE": "x", "NEWLINE": "mac"}, "not one of"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.inputs {
				if k == "PATH" {
					v = filepath.Join(dir, v)
				}
				t.Setenv("INPUT_"+k, v)
			}
			if err := run(&task.Run{}, newFake()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %v, want %q", err, tt.want)
			}
		})
	}
}
