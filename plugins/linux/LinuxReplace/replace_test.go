// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/linux/internal/fileattrs"
)

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, before, regexp, replace, after string
		more                                 map[string]string
	}{
		{"replace each line", "#Port 22\nPort 23\nx\n", `^#?Port .*$`, "Port 2222", "Port 2222\nPort 2222\nx\n", nil},
		{"groups", "a=1\nb=2\n", `^(\w+)=1$`, "${1}=on", "a=on\nb=2\n", nil},
		{"no match", "a\n", `^zzz$`, "y", "a\n", nil},
		{"same text is no change", "x=1\n", `^x=1$`, "x=1", "x=1\n", nil},
		{"crlf: $ before the CR", "a=1\r\nb=1\r\n", `=1$`, "=2", "a=2\r\nb=2\r\n", nil},
		{"spaces kept", "a\n", `^a$`, "  a  ", "  a  \n", nil},
		{"pattern spaces kept", "Listen 80\nListenX 1\n", `^Listen `, "Listen=", "Listen=80\nListenX 1\n", nil},
		{"remove lines", "a\n#c\nb\n", `^#.*\n`, "", "a\nb\n", nil},
		{"only after", "x=1\n[s]\nx=1\n", `^x=1$`, "x=2", "x=1\n[s]\nx=2\n", map[string]string{"AFTER": `\[s\]`}},
		{"only before", "x=1\n[s]\nx=1\n[t]\nx=1\n", `^x=1$`, "x=2", "x=2\n[s]\nx=2\n[t]\nx=1\n", map[string]string{"BEFORE": `\[t\]`}},
		{"between after and before", "x=1\n[s]\nx=1\n[t]\nx=1\n[t]\n", `^x=1$`, "x=2", "x=1\n[s]\nx=2\n[t]\nx=1\n[t]\n", map[string]string{"AFTER": `\[s\]`, "BEFORE": `\[t\]`}},
		{"after with an alternation", "x=1\nB\nx=1\n", `^x=1$`, "x=2", "x=1\nB\nx=2\n", map[string]string{"AFTER": "A|B"}},
		{"after with a group keeps the right part", "x=1\nkey=v\nx=1\n", `^x=1$`, "x=2", "x=1\nkey=v\nx=2\n", map[string]string{"AFTER": `(key)=(v)`}},
		{"after matches nothing", "x=1\n", `^x=1$`, "x=2", "x=1\n", map[string]string{"AFTER": "zzz"}},
		{"latin-1 kept as latin-1", "caf\xe9=1\n", `=1$`, "=\u00e9", "caf\xe9=\xe9\n", map[string]string{"ENCODING": "latin-1"}},
		{"latin-1 regexp sees the letter", "caf\xe9\n", `^caf\x{e9}$`, "cafe", "cafe\n", map[string]string{"ENCODING": "ISO-8859-1"}},
		{"ascii", "a=1\n", `=1`, "=2", "a=2\n", map[string]string{"ENCODING": "ascii"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "demo.conf")
			os.WriteFile(p, []byte(tt.before), 0o644)
			t.Setenv("INPUT_PATH", p)
			t.Setenv("INPUT_REGEXP", tt.regexp)
			t.Setenv("INPUT_REPLACE", tt.replace)
			for k, v := range tt.more {
				t.Setenv("INPUT_"+k, v)
			}
			want := tt.after != tt.before

			r := &task.Run{CheckOnly: true}
			if err := run(r); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(p); string(b) != tt.before || r.Changed != want {
				t.Fatalf("checkOnly wrote %q, changed %v", b, r.Changed)
			}
			r = &task.Run{}
			if err := run(r); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(p); string(b) != tt.after || r.Changed != want {
				t.Errorf("file %q changed %v, want %q %v", b, r.Changed, tt.after, want)
			}
			r = &task.Run{}
			if err := run(r); err != nil || r.Changed {
				t.Errorf("second run changed %v, %v", r.Changed, err)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "f"), []byte("a\n"), 0o644)
	tests := []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"path required", map[string]string{"REGEXP": "a"}, "path is required"},
		{"regexp required", map[string]string{"PATH": "f"}, "regexp is required"},
		{"bad regexp", map[string]string{"PATH": "f", "REGEXP": "("}, "not a valid"},
		{"missing file", map[string]string{"PATH": "nope", "REGEXP": "a"}, "does not exist"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.inputs {
				if k == "PATH" {
					v = filepath.Join(dir, v)
				}
				t.Setenv("INPUT_"+k, v)
			}
			if err := run(&task.Run{}); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %v, want %q", err, tt.want)
			}
		})
	}
}

// setup writes before to a file in a new folder and sets the path input and inputs.
func setup(t *testing.T, before string, mode fs.FileMode, inputs map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "demo.conf")
	if err := os.WriteFile(p, []byte(before), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil { // past the umask
		t.Fatal(err)
	}
	t.Setenv("INPUT_PATH", p)
	for k, v := range inputs {
		t.Setenv("INPUT_"+k, v)
	}
	return p
}

// twice runs the task for real twice: the first must change, the second must not.
func twice(t *testing.T) {
	t.Helper()
	r := &task.Run{}
	if err := run(r); err != nil || !r.Changed {
		t.Fatalf("first run changed %v, %v", r.Changed, err)
	}
	r = &task.Run{}
	if err := run(r); err != nil || r.Changed {
		t.Fatalf("second run changed %v, %v", r.Changed, err)
	}
}

func TestModeWithoutMatch(t *testing.T) {
	task.Out = io.Discard
	p := setup(t, "a\n", 0o644, map[string]string{"REGEXP": "^zzz$", "MODE": "0600"})
	r := &task.Run{CheckOnly: true}
	if err := run(r); err != nil || !r.Changed {
		t.Fatalf("checkOnly changed %v, %v", r.Changed, err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o644 {
		t.Fatalf("checkOnly set the mode %v", fi.Mode())
	}
	twice(t)
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode())
	}
}

func TestOwner(t *testing.T) {
	task.Out = io.Discard
	if os.Geteuid() != 0 {
		t.Skip("changing the owner needs root")
	}
	p := setup(t, "a=1\n", 0o644, map[string]string{"REGEXP": "=1$", "REPLACE": "=2", "OWNER": "65534", "GROUP": "65534"})
	twice(t)
	fi, _ := os.Stat(p)
	if uid, gid, _ := textfile.Owner(fi); uid != 65534 || gid != 65534 {
		t.Errorf("owner %d:%d, want 65534:65534", uid, gid)
	}
}

func TestValidate(t *testing.T) {
	task.Out = io.Discard
	p := setup(t, "a=1\n", 0o644, map[string]string{"REGEXP": "=1$", "REPLACE": "=2", "VALIDATE": "grep -q ^a=2$ %s"})
	twice(t)
	if b, _ := os.ReadFile(p); string(b) != "a=2\n" {
		t.Errorf("file holds %q", b)
	}
	p = setup(t, "a=1\n", 0o644, map[string]string{"REGEXP": "=1$", "REPLACE": "=3", "VALIDATE": "grep -q ^a=2$ %s"})
	r := &task.Run{}
	if err := run(r); err == nil || !strings.Contains(err.Error(), "rejected") || r.Changed {
		t.Fatalf("a refused text: error %v, changed %v", err, r.Changed)
	}
	if b, _ := os.ReadFile(p); string(b) != "a=1\n" {
		t.Errorf("a refused text was written: %q", b)
	}
}

func TestBackupAndDiff(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	p := setup(t, "a=1\n", 0o644, map[string]string{"REGEXP": "=1$", "REPLACE": "=2", "BACKUP": "true", "DIFF": "true"})
	if err := run(&task.Run{}); err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(p + ".*~")
	if len(matches) != 1 {
		t.Fatalf("backups %v", matches)
	}
	if b, _ := os.ReadFile(matches[0]); string(b) != "a=1\n" {
		t.Errorf("backup holds %q", b)
	}
	s := out.String()
	if !strings.Contains(s, "variable=backupFile;isOutput=true]"+matches[0]) || !strings.Contains(s, "-a=1\n") || !strings.Contains(s, "+a=2\n") {
		t.Errorf("no backupFile output or diff in %q", s)
	}
}

func TestEncodingRefusals(t *testing.T) {
	task.Out = io.Discard
	p := setup(t, "caf\xe9\n", 0o644, map[string]string{"REGEXP": "caf", "REPLACE": "x", "ENCODING": "ascii"})
	if err := run(&task.Run{}); err == nil || !strings.Contains(err.Error(), "0xE9") {
		t.Errorf("an ascii file with a high byte: %v", err)
	}
	p = setup(t, "a\n", 0o644, map[string]string{"REGEXP": "a", "REPLACE": "\u20ac", "ENCODING": "latin-1", "MODE": "0600"})
	r := &task.Run{}
	if err := run(r); err == nil || !strings.Contains(err.Error(), "latin-1 cannot hold") || r.Changed {
		t.Errorf("a euro sign in latin-1: %v, changed %v", err, r.Changed)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o644 {
		t.Errorf("a refused text still set the mode %v", fi.Mode())
	}
}

// TestUnsafeWrites writes a file whose folder refuses new files, which only a write in place can do.
func TestUnsafeWrites(t *testing.T) {
	task.Out = io.Discard
	if os.Geteuid() == 0 {
		t.Skip("root may create files in any folder")
	}
	p := setup(t, "a=1\n", 0o666, map[string]string{"REGEXP": "=1$", "REPLACE": "=2"})
	dir := filepath.Dir(p)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	if err := run(&task.Run{}); err == nil {
		t.Fatal("the safe write into a read-only folder worked")
	}
	t.Setenv("INPUT_UNSAFEWRITES", "true")
	twice(t)
	if b, _ := os.ReadFile(p); string(b) != "a=2\n" {
		t.Errorf("file holds %q", b)
	}
}

// TestAttributesThroughLink sets chattr flags on the file a link points to, not on the link.
func TestAttributesThroughLink(t *testing.T) {
	task.Out = io.Discard
	target := setup(t, "a=1\n", 0o644, map[string]string{"REGEXP": "=1$", "REPLACE": "=2", "ATTRIBUTES": "+A"})
	if _, err := fileattrs.GetFlags(target); err != nil {
		t.Skip("no chattr flags here:", err)
	}
	link := filepath.Join(filepath.Dir(target), "link.conf")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	t.Setenv("INPUT_PATH", link)
	twice(t)
	if flags, err := fileattrs.GetFlags(target); err != nil || flags&fileattrs.FlagBits['A'] == 0 {
		t.Errorf("target flags %x, %v; want A set", flags, err)
	}
}
