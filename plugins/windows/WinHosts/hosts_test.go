// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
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

// inputs is a getter over a map keyed by input name as task.yaml writes it.
func inputs(m map[string]string) func(string) string { return func(n string) string { return m[n] } }

// The start of the hosts file Windows ships, with its comments.
const stock = "# Copyright (c) 1993-2009 Microsoft Corp.\r\n#\r\n# For example:\r\n#\r\n#      102.54.94.97     rhino.acme.com          # source server\r\n#       38.25.63.10     x.acme.com              # x client host\r\n\r\n# localhost name resolution is handled within DNS itself.\r\n#\t127.0.0.1       localhost\r\n#\t::1             localhost\r\n"

func TestRun(t *testing.T) {
	task.Out = io.Discard
	app := func(kv ...string) map[string]string {
		m := map[string]string{"hostname": "app.example.local", "ip": "10.0.0.5"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	tests := []struct {
		name, before string
		in           map[string]string
		after        string
	}{
		{"add to the stock file", stock, app(), stock + "10.0.0.5\tapp.example.local\r\n"},
		{"present already", "10.0.0.5 app.example.local\r\n", app(), "10.0.0.5 app.example.local\r\n"},
		{"present in another case", "10.0.0.5 APP.Example.LOCAL\r\n", app(), "10.0.0.5 APP.Example.LOCAL\r\n"},
		{"present on a shared line", "10.0.0.5\tweb app.example.local api # front\r\n", app(), "10.0.0.5\tweb app.example.local api # front\r\n"},
		{"ipv6 written another way", "fd00:0:0::5 app.example.local\r\n", app("ip", "fd00::5"), "fd00:0:0::5 app.example.local\r\n"},
		{"set drops the only name of another line", "10.0.0.1 app.example.local\r\n127.0.0.1 localhost\r\n", app(),
			"127.0.0.1 localhost\r\n10.0.0.5\tapp.example.local\r\n"},
		{"set removes the name from a shared line", "10.0.0.1  web  app.example.local\tapi # old\r\n", app(),
			"10.0.0.1  web\tapi # old\r\n10.0.0.5\tapp.example.local\r\n"},
		{"set removes the first name", "10.0.0.1 app.example.local other # c\r\n", app(), "10.0.0.1 other # c\r\n10.0.0.5\tapp.example.local\r\n"},
		{"set removes it from ipv6 too", "::1 app.example.local\r\n10.0.0.5 app.example.local\r\n", app(), "10.0.0.5 app.example.local\r\n"},
		{"add keeps the other address", "10.0.0.1 app.example.local\r\n", app("mode", "add"), "10.0.0.1 app.example.local\r\n10.0.0.5\tapp.example.local\r\n"},
		{"add present already", "10.0.0.1 app.example.local\r\n10.0.0.5 app.example.local\r\n", app("mode", "ADD"), "10.0.0.1 app.example.local\r\n10.0.0.5 app.example.local\r\n"},
		{"aliases join the host's line before its comment", "10.0.0.5 app.example.local # web\r\n", app("aliases", "api\napp.example.local\nAPI, www"),
			"10.0.0.5 app.example.local api www # web\r\n"},
		{"aliases present elsewhere on the address", "10.0.0.5 api\r\n10.0.0.5 app.example.local\r\n", app("aliases", "api"), "10.0.0.5 api\r\n10.0.0.5 app.example.local\r\n"},
		{"host missing, an alias present", "10.0.0.5 api\r\n", app("aliases", "api\nwww"), "10.0.0.5 api\r\n10.0.0.5\tapp.example.local www\r\n"},
		{"set moves an alias", "10.0.0.9 api\r\n10.0.0.5 app.example.local\r\n", app("aliases", "api"), "10.0.0.5 app.example.local api\r\n"},
		{"comments untouched", "# 10.0.0.1 app.example.local\r\n10.0.0.2 x # app.example.local\r\n", app(),
			"# 10.0.0.1 app.example.local\r\n10.0.0.2 x # app.example.local\r\n10.0.0.5\tapp.example.local\r\n"},
		{"a line without an address untouched", "app.example.local 10.0.0.1\r\n10.0.0.5.1 app.example.local\r\n", app(),
			"app.example.local 10.0.0.1\r\n10.0.0.5.1 app.example.local\r\n10.0.0.5\tapp.example.local\r\n"},
		{"lf kept", "127.0.0.1 localhost\n", app(), "127.0.0.1 localhost\n10.0.0.5\tapp.example.local\n"},
		{"no final newline kept", "127.0.0.1 localhost", app(), "127.0.0.1 localhost\r\n10.0.0.5\tapp.example.local"},
		{"empty file gets crlf", "", app(), "10.0.0.5\tapp.example.local\r\n"},
		{"bom kept", "\xEF\xBB\xBF127.0.0.1 localhost\r\n", app(), "\xEF\xBB\xBF127.0.0.1 localhost\r\n10.0.0.5\tapp.example.local\r\n"},
		{"stray carriage return", "10.0.0.1 a\n10.0.0.1 app.example.local\r\n", app(), "10.0.0.1 a\n10.0.0.5\tapp.example.local\n"},
		{"absent on its address", "10.0.0.5 app.example.local\r\n10.0.0.1 app.example.local\r\n", app("state", "absent"), "10.0.0.1 app.example.local\r\n"},
		{"absent everywhere", "10.0.0.5 app.example.local # x\r\n::1 web APP.example.local\r\n# 10.0.0.1 app.example.local\r\n",
			map[string]string{"hostname": "app.example.local", "state": "absent"}, "::1 web\r\n# 10.0.0.1 app.example.local\r\n"},
		{"absent empties the file", "10.0.0.5 app.example.local\r\n", app("state", "absent"), ""},
		{"absent keeps the bom of an emptied file", "\xEF\xBB\xBF10.0.0.5 app.example.local\r\n", app("state", "absent"), "\xEF\xBB\xBF"},
		{"absent with aliases", "10.0.0.5 app.example.local api www\r\n", app("state", "absent", "aliases", "api"), "10.0.0.5 www\r\n"},
		{"absent already", stock, app("state", "absent"), stock},
		{"absent ignores the mode", "10.0.0.1 app.example.local\r\n", app("state", "absent", "mode", "add"), "10.0.0.1 app.example.local\r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "hosts")
			os.WriteFile(p, []byte(tt.before), 0o644)
			tt.in["file"] = p
			want := tt.after != tt.before
			f := newFake()

			r := &task.Run{CheckOnly: true}
			if err := run(r, f, inputs(tt.in), ""); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(p); string(b) != tt.before || r.Changed != want {
				t.Fatalf("checkOnly wrote %q, changed %v", b, r.Changed)
			}
			r = &task.Run{}
			if err := run(r, f, inputs(tt.in), ""); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(p); string(b) != tt.after || r.Changed != want {
				t.Errorf("file %q changed %v,\n want %q %v", b, r.Changed, tt.after, want)
			}
			r = &task.Run{}
			if err := run(r, f, inputs(tt.in), ""); err != nil || r.Changed {
				t.Errorf("second run changed %v, %v", r.Changed, err)
			}
		})
	}
}

// The default file is the one main passes when the input file is empty.
func TestDefaultFile(t *testing.T) {
	task.Out = io.Discard
	p := filepath.Join(t.TempDir(), "hosts")
	os.WriteFile(p, []byte(stock), 0o644)
	in := inputs(map[string]string{"hostname": "mz-test.minzo.local", "ip": "127.0.0.2"})
	if err := run(&task.Run{}, newFake(), in, p); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); !strings.HasSuffix(string(b), "127.0.0.2\tmz-test.minzo.local\r\n") {
		t.Errorf("file %q", b)
	}
	if err := run(&task.Run{}, newFake(), in, ""); err == nil || !strings.Contains(err.Error(), "SystemRoot") {
		t.Errorf("without SystemRoot: %v", err)
	}
}

// The inputs as the agent passes them, through the environment.
func TestEnvInputs(t *testing.T) {
	task.Out = io.Discard
	p := filepath.Join(t.TempDir(), "hosts")
	os.WriteFile(p, []byte("10.0.0.1 mz-a\r\n"), 0o644)
	t.Setenv("INPUT_HOSTNAME", "  mz-a\n")
	t.Setenv("INPUT_IP", "10.0.0.2")
	t.Setenv("INPUT_ALIASES", "mz-b\r\nmz-c\r\n")
	t.Setenv("INPUT_FILE", p)
	if err := run(&task.Run{}, newFake(), envInput, ""); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "10.0.0.2\tmz-a mz-b mz-c\r\n" {
		t.Errorf("file %q", b)
	}
}

func TestMissingFile(t *testing.T) {
	task.Out = io.Discard
	p := filepath.Join(t.TempDir(), "hosts")
	err := run(&task.Run{}, newFake(), inputs(map[string]string{"hostname": "mz-a", "ip": "10.0.0.1", "file": p}), "")
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("present: %v", err)
	}
	r := &task.Run{}
	if err := run(r, newFake(), inputs(map[string]string{"hostname": "mz-a", "state": "absent", "file": p}), ""); err != nil || r.Changed {
		t.Errorf("absent: %v, changed %v", err, r.Changed)
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("a missing file was created")
	}
}

func TestAttributes(t *testing.T) {
	task.Out = io.Discard
	p := filepath.Join(t.TempDir(), "hosts")
	os.WriteFile(p, []byte("10.0.0.1 mz-a\r\n"), 0o644)
	in := map[string]string{"hostname": "mz-a", "ip": "10.0.0.1", "file": p}
	f := newFake()
	f.m[p] = readOnly | 0x20
	if err := run(&task.Run{}, f, inputs(in), ""); err != nil {
		t.Errorf("a read-only file that needs no change fails: %v", err)
	}
	in["ip"] = "10.0.0.2"
	if r := (&task.Run{CheckOnly: true}); run(r, f, inputs(in), "") != nil || !r.Changed {
		t.Errorf("checkOnly on a read-only file: changed %v, want a warning and true", r.Changed)
	}
	if err := run(&task.Run{}, f, inputs(in), ""); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("err %v, want read-only", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "10.0.0.1 mz-a\r\n" {
		t.Errorf("a read-only file changed: %q", b)
	}
	f.m[p] = hidden | system | 0x20
	if err := run(&task.Run{CheckOnly: true}, f, inputs(in), ""); err != nil || len(f.adds) != 0 {
		t.Errorf("checkOnly: %v, adds %v", err, f.adds)
	}
	if err := run(&task.Run{}, f, inputs(in), ""); err != nil || len(f.adds) != 1 || f.adds[0] != hidden|system {
		t.Errorf("hidden and system not put back: %v, adds %v", err, f.adds)
	}
}

func TestNeedsAdministrator(t *testing.T) {
	task.Out = io.Discard
	p := filepath.Join(t.TempDir(), "hosts")
	os.WriteFile(p, []byte("10.0.0.1 mz-a\r\n"), 0o644)
	denied := func(path string, _ []byte) error { return &fs.PathError{Op: "open", Path: path, Err: fs.ErrPermission} }
	inPlace := writeInPlace
	writeText, writeInPlace = denied, denied
	t.Cleanup(func() { writeText, writeInPlace = textfile.Write, inPlace })
	f := newFake()
	err := run(&task.Run{}, f, inputs(map[string]string{"hostname": "mz-a", "ip": "10.0.0.2", "file": p}), "")
	if err == nil || !strings.Contains(err.Error(), "needs an agent running as administrator") || len(f.adds) != 0 {
		t.Errorf("err %v, adds %v", err, f.adds)
	}
}

// TestRenameRefused: Defender refuses replacing the real hosts file by a rename; the task then writes it in place.
func TestRenameRefused(t *testing.T) {
	task.Out = io.Discard
	p := filepath.Join(t.TempDir(), "hosts")
	os.WriteFile(p, []byte("10.0.0.1 mz-a\r\n"), 0o644)
	writeText = func(path string, _ []byte) error {
		return &fs.PathError{Op: "rename", Path: path, Err: fs.ErrPermission}
	}
	t.Cleanup(func() { writeText = textfile.Write })
	if err := run(&task.Run{}, newFake(), inputs(map[string]string{"hostname": "mz-a", "ip": "10.0.0.2", "file": p}), ""); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); !strings.Contains(string(b), "10.0.0.2") {
		t.Errorf("file not written in place: %q", b)
	}
}

func TestUTF16Untouched(t *testing.T) {
	task.Out = io.Discard
	for name, data := range map[string]string{"le": "\xFF\xFE1\x00\r\x00\n\x00", "be": "\xFE\xFF\x001", "no bom": "1\x00 \x00"} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "hosts")
			os.WriteFile(p, []byte(data), 0o644)
			err := run(&task.Run{}, newFake(), inputs(map[string]string{"hostname": "mz-a", "ip": "10.0.0.1", "file": p}), "")
			if err == nil || !strings.Contains(err.Error(), "UTF-16") {
				t.Errorf("err %v", err)
			}
			if b, _ := os.ReadFile(p); string(b) != data {
				t.Errorf("file changed to %q", b)
			}
		})
	}
}

func TestBadName(t *testing.T) {
	for _, ok := range []string{"a", "localhost", "app.example.local", "A-1.b2", "1a", "x.1a", strings.Repeat("a", 63), strings.Repeat("a.", 126) + "a"} {
		if why := badName(ok); why != "" {
			t.Errorf("badName(%q) = %s", ok, why)
		}
	}
	for _, bad := range []string{"", ".", "a.", ".a", "a..b", "-a", "a-", "a.-b", "a_b", "a b", "a*", "*.a", "10.0.0.1", "123", "a.123",
		"::1", "a:b", "é", strings.Repeat("a", 64), strings.Repeat("a.", 127) + "a", "a\x00"} {
		if badName(bad) == "" {
			t.Errorf("badName(%q) accepted it", bad)
		}
	}
}
