// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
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

// u16 writes s as UTF-16 in the byte order given, with a byte order mark when bom is true.
func u16(s string, big, bom bool) string {
	var b []byte
	put := func(c uint16) {
		if big {
			b = append(b, byte(c>>8), byte(c))
		} else {
			b = append(b, byte(c), byte(c>>8))
		}
	}
	if bom {
		put(0xFEFF)
	}
	for _, r := range s {
		put(uint16(r)) // the tests use the Basic Multilingual Plane only
	}
	return string(b)
}

func TestUTF16(t *testing.T) {
	task.Out = io.Discard
	for _, tt := range []struct {
		name, before, enc, after string
	}{
		{"le by its mark", u16("a\r\n", false, true), "", u16("a\r\nb\r\n", false, true)},
		{"be by its mark", u16("a\n", true, true), "auto", u16("a\nb\n", true, true)},
		{"le without a mark when told", u16("a\r\n", false, false), "utf-16le", u16("a\r\nb\r\n", false, false)},
		{"be without a mark when told", u16("名\r\n", true, false), "utf-16be", u16("名\r\nb\r\n", true, false)},
		{"a new utf-16 file gets a mark", "", "utf-16le", u16("b\r\n", false, true)},
		{"utf-8 kept as utf-8", "a\r\n", "utf-8", "a\r\nb\r\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "u.txt")
			if tt.before != "" {
				os.WriteFile(p, []byte(tt.before), 0o644)
			}
			t.Setenv("INPUT_PATH", p)
			t.Setenv("INPUT_LINE", "b")
			t.Setenv("INPUT_ENCODING", tt.enc)
			t.Setenv("INPUT_CREATE", "true")
			for i, want := range []bool{true, false} {
				r := &task.Run{}
				if err := run(r, newFake()); err != nil || r.Changed != want {
					t.Fatalf("run %d: changed %v err %v", i+1, r.Changed, err)
				}
			}
			if b, _ := os.ReadFile(p); string(b) != tt.after {
				t.Errorf("file %q, want %q", b, tt.after)
			}
		})
	}
	// Files the encoding cannot read back byte for byte are left as they are.
	for name, c := range map[string]struct{ data, enc, want string }{
		"no mark, auto":       {"a\x00\r\x00\n\x00", "", "NUL bytes"},
		"odd length":          {"\xFF\xFEa\x00b", "", "odd number"},
		"unpaired surrogate":  {"\xFF\xFE\x00\xD8a\x00", "", "unpaired surrogate"},
		"le mark, told be":    {"\xFF\xFEa\x00", "utf-16be", "byte order mark"},
		"le mark, told utf8":  {"\xFF\xFEa\x00", "utf-8", "UTF-16 LE"},
		"utf-8 mark, told le": {"\xEF\xBB\xBFa", "utf-16le", "UTF-8 byte order mark"},
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "u.txt")
			os.WriteFile(p, []byte(c.data), 0o644)
			t.Setenv("INPUT_PATH", p)
			t.Setenv("INPUT_LINE", "b")
			t.Setenv("INPUT_ENCODING", c.enc)
			if err := run(&task.Run{}, newFake()); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err %v, want %q", err, c.want)
			}
			if b, _ := os.ReadFile(p); string(b) != c.data {
				t.Errorf("file changed to %q", b)
			}
		})
	}
}

func TestBackrefs(t *testing.T) {
	task.Out = io.Discard
	for _, tt := range []struct{ name, before, after string }{
		{"groups fill the line", "a\r\nPort 22 # ssh\r\n", "a\r\nListen 22 # ssh\r\n"},
		{"no match adds nothing", "a\r\n", "a\r\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "c.txt")
			os.WriteFile(p, []byte(tt.before), 0o644)
			for k, v := range map[string]string{"PATH": p, "REGEXP": `^(Port|Listen) (\d+)(.*)$`, "LINE": "Listen ${2}${3}", "BACKREFS": "true"} {
				t.Setenv("INPUT_"+k, v)
			}
			for i, want := range []bool{tt.before != tt.after, false} {
				r := &task.Run{}
				if err := run(r, newFake()); err != nil || r.Changed != want {
					t.Fatalf("run %d: changed %v err %v", i+1, r.Changed, err)
				}
			}
			if b, _ := os.ReadFile(p); string(b) != tt.after {
				t.Errorf("file %q, want %q", b, tt.after)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	task.Out = io.Discard
	defer func() { runValidate = realValidate }()
	p := filepath.Join(t.TempDir(), "app.config")
	os.WriteFile(p, []byte("a\r\n"), 0o644)
	t.Setenv("INPUT_PATH", p)
	t.Setenv("INPUT_LINE", "b")
	t.Setenv("INPUT_VALIDATE", "checker --file %s --strict")
	var seen []string
	reject := false
	runValidate = func(argv []string) error {
		data, err := os.ReadFile(argv[2])
		seen = append(seen, fmt.Sprintf("%s %s %s %q %v", argv[0], argv[1], argv[3], data, err))
		if filepath.Ext(argv[2]) != ".config" {
			t.Errorf("the temporary file %s lacks the extension", argv[2])
		}
		if reject {
			return errors.New("rejected")
		}
		return nil
	}
	if r := (&task.Run{CheckOnly: true}); run(r, newFake()) != nil || !r.Changed || len(seen) > 0 {
		t.Errorf("checkOnly ran %q", seen)
	}
	reject = true
	// A rejected or missing validate command fails before the change, so the step reports none.
	if r := (&task.Run{}); run(r, newFake()) == nil || r.Changed {
		t.Errorf("rejected: changed %v", r.Changed)
	}
	if err := run(&task.Run{}, newFake()); err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Errorf("err %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "a\r\n" {
		t.Errorf("a rejected change was written: %q", b)
	}
	reject = false
	if err := run(&task.Run{}, newFake()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "a\r\nb\r\n" || len(seen) != 3 || seen[2] != `checker --file --strict "a\r\nb\r\n" <nil>` {
		t.Errorf("file %q, validate calls %q", b, seen)
	}
	seen = nil
	if r := (&task.Run{}); run(r, newFake()) != nil || r.Changed || len(seen) > 0 {
		t.Errorf("no change still ran %q", seen)
	}
	// The real runner names a program that is not there.
	if err := realValidate([]string{"mz-no-such-checker", "x"}); err == nil || !strings.Contains(err.Error(), "not on this machine") {
		t.Errorf("a missing program: %v", err)
	}
}

var realValidate = runValidate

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
