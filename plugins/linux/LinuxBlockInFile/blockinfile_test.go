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

const (
	b = "# BEGIN MANAGED BLOCK"
	e = "# END MANAGED BLOCK"
)

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, before string
		inputs       map[string]string
		after        string
	}{
		{"append a new block", "a\n", map[string]string{"BLOCK": "x=1\n  y=2\n"}, "a\n" + b + "\nx=1\n  y=2\n" + e + "\n"},
		{"replace in place", "a\n" + b + "\nold\n" + e + "\nz\n", map[string]string{"BLOCK": "new"}, "a\n" + b + "\nnew\n" + e + "\nz\n"},
		{"block kept", "a\n" + b + "\nx\n" + e + "\n", map[string]string{"BLOCK": "x"}, "a\n" + b + "\nx\n" + e + "\n"},
		{"two blocks become one", b + "\n1\n" + e + "\nm\n" + b + "\n2\n" + e + "\n", map[string]string{"BLOCK": "x"}, b + "\nx\n" + e + "\nm\n"},
		{"insert after", "[s]\nk\n", map[string]string{"BLOCK": "x", "INSERTAFTER": `^\[s\]`}, "[s]\n" + b + "\nx\n" + e + "\nk\n"},
		{"insert at the top", "a\n", map[string]string{"BLOCK": "x", "INSERTBEFORE": "BOF"}, b + "\nx\n" + e + "\na\n"},
		{"own marker", "a\n", map[string]string{"BLOCK": "x", "MARKER": "// {mark} app"}, "a\n// BEGIN app\nx\n// END app\n"},
		{"crlf kept", "a\r\n", map[string]string{"BLOCK": "x\r\ny"}, "a\r\n" + b + "\r\nx\r\ny\r\n" + e + "\r\n"},
		{"absent", "a\n" + b + "\nx\n" + e + "\nz\n", map[string]string{"STATE": "absent"}, "a\nz\n"},
		{"absent kept", "a\n", map[string]string{"STATE": "absent"}, "a\n"},
		{"create", "", map[string]string{"BLOCK": "x", "CREATE": "true"}, b + "\nx\n" + e + "\n"},
		{"own begin and end words", "a\n", map[string]string{"BLOCK": "x", "MARKERBEGIN": "START", "MARKEREND": "STOP"}, "a\n# START MANAGED BLOCK\nx\n# STOP MANAGED BLOCK\n"},
		{"own words replaced in place", "a\n# 1 MANAGED BLOCK\nold\n# 2 MANAGED BLOCK\n", map[string]string{"BLOCK": "x", "MARKERBEGIN": "1", "MARKEREND": "2"}, "a\n# 1 MANAGED BLOCK\nx\n# 2 MANAGED BLOCK\n"},
		{"append newline", "[s]\nk\n", map[string]string{"BLOCK": "x", "INSERTAFTER": `^\[s\]`, "APPENDNEWLINE": "true"}, "[s]\n" + b + "\nx\n" + e + "\n\nk\n"},
		{"append newline at the end", "a\n", map[string]string{"BLOCK": "x", "APPENDNEWLINE": "true"}, "a\n" + b + "\nx\n" + e + "\n"},
		{"append newline next to a blank", "[s]\n\nk\n", map[string]string{"BLOCK": "x", "INSERTAFTER": `^\[s\]`, "APPENDNEWLINE": "true"}, "[s]\n" + b + "\nx\n" + e + "\n\nk\n"},
		{"prepend newline", "a\n", map[string]string{"BLOCK": "x", "PREPENDNEWLINE": "true"}, "a\n\n" + b + "\nx\n" + e + "\n"},
		{"prepend newline at the top", "a\n", map[string]string{"BLOCK": "x", "INSERTBEFORE": "BOF", "PREPENDNEWLINE": "true"}, b + "\nx\n" + e + "\na\n"},
		{"prepend newline next to a blank", "a\n\n", map[string]string{"BLOCK": "x", "PREPENDNEWLINE": "true"}, "a\n\n" + b + "\nx\n" + e + "\n"},
		{"both newlines on a kept block", "a\n" + b + "\nx\n" + e + "\nz\n", map[string]string{"BLOCK": "x", "APPENDNEWLINE": "true", "PREPENDNEWLINE": "true"}, "a\n\n" + b + "\nx\n" + e + "\n\nz\n"},
		{"validate passes", "a\n", map[string]string{"BLOCK": "x", "VALIDATE": "grep -q MANAGED %s"}, "a\n" + b + "\nx\n" + e + "\n"},
		{"insert at the end by name", "a\n", map[string]string{"BLOCK": "x", "INSERTAFTER": "EOF"}, "a\n" + b + "\nx\n" + e + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "demo.conf")
			if tt.inputs["CREATE"] == "" {
				os.WriteFile(p, []byte(tt.before), 0o644)
			}
			t.Setenv("INPUT_PATH", p)
			for k, v := range tt.inputs {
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
	os.WriteFile(filepath.Join(dir, "open"), []byte(b+"\nx\n"), 0o644)
	tests := []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"path required", map[string]string{}, "path is required"},
		{"marker without mark", map[string]string{"PATH": "f", "MARKER": "# managed"}, "{mark}"},
		{"missing file", map[string]string{"PATH": "nope"}, "does not exist"},
		{"no end marker", map[string]string{"PATH": "open"}, "no \"# END"},
		{"both positions", map[string]string{"PATH": "f", "INSERTAFTER": "a", "INSERTBEFORE": "b"}, "not both"},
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

// runTwice runs the task in checkOnly, for real, and again, and returns what each run reported.
func runTwice(t *testing.T) (check, first, second bool) {
	t.Helper()
	for i, checkOnly := range []bool{true, false, false} {
		r := &task.Run{CheckOnly: checkOnly}
		if err := run(r); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
		switch i {
		case 0:
			check = r.Changed
		case 1:
			first = r.Changed
		default:
			second = r.Changed
		}
	}
	return
}

func TestModeOnly(t *testing.T) {
	task.Out = io.Discard
	p := filepath.Join(t.TempDir(), "f")
	body := "a\n" + b + "\nx\n" + e + "\n"
	os.WriteFile(p, []byte(body), 0o644)
	os.Chmod(p, 0o644)
	t.Setenv("INPUT_PATH", p)
	t.Setenv("INPUT_BLOCK", "x")
	t.Setenv("INPUT_MODE", "0600")
	if check, first, second := runTwice(t); !check || !first || second {
		t.Fatalf("changed %v %v %v, want true true false", check, first, second)
	}
	fi, _ := os.Stat(p)
	if got, _ := os.ReadFile(p); string(got) != body || fi.Mode().Perm() != 0o600 {
		t.Errorf("file %q mode %v", got, fi.Mode())
	}
	t.Setenv("INPUT_MODE", "g+w")
	if _, first, second := runTwice(t); !first || second {
		t.Errorf("symbolic mode changed %v %v", first, second)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o620 {
		t.Errorf("mode %v, want 0620", fi.Mode())
	}
}

func TestCreateWithMode(t *testing.T) {
	task.Out = io.Discard
	p := filepath.Join(t.TempDir(), "new.conf")
	t.Setenv("INPUT_PATH", p)
	t.Setenv("INPUT_BLOCK", "x")
	t.Setenv("INPUT_CREATE", "true")
	t.Setenv("INPUT_MODE", "0640")
	if check, first, second := runTwice(t); !check || !first || second {
		t.Fatalf("changed %v %v %v", check, first, second)
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("stat %v %v, want 0640", fi, err)
	}
}

func TestOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	task.Out = io.Discard
	p := filepath.Join(t.TempDir(), "f")
	os.WriteFile(p, []byte("a\n"), 0o644)
	t.Setenv("INPUT_PATH", p)
	t.Setenv("INPUT_BLOCK", "x")
	t.Setenv("INPUT_OWNER", "65534")
	t.Setenv("INPUT_GROUP", "65534")
	if check, first, second := runTwice(t); !check || !first || second {
		t.Fatalf("changed %v %v %v", check, first, second)
	}
	fi, _ := os.Stat(p)
	if uid, gid, _ := textfile.Owner(fi); uid != 65534 || gid != 65534 {
		t.Errorf("owner %d:%d", uid, gid)
	}
}

func TestDanglingLink(t *testing.T) {
	task.Out = io.Discard
	dir := t.TempDir()
	link, target := filepath.Join(dir, "link"), filepath.Join(dir, "target")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	t.Setenv("INPUT_PATH", link)
	t.Setenv("INPUT_BLOCK", "x")
	t.Setenv("INPUT_CREATE", "true")
	t.Setenv("INPUT_MODE", "0600")
	if check, first, second := runTwice(t); !check || !first || second {
		t.Fatalf("changed %v %v %v", check, first, second)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("the link is gone: %v %v", fi, err)
	}
	if fi, err := os.Stat(target); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("target %v %v", fi, err)
	}
}

func TestDiffAndValidate(t *testing.T) {
	var out strings.Builder
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	p := filepath.Join(t.TempDir(), "f")
	os.WriteFile(p, []byte("a\n"), 0o644)
	t.Setenv("INPUT_PATH", p)
	t.Setenv("INPUT_BLOCK", "x")
	t.Setenv("INPUT_DIFF", "true")
	t.Setenv("INPUT_VALIDATE", "grep -q NOTTHERE %s")
	os.Chmod(p, 0o644)
	r := &task.Run{CheckOnly: true}
	if err := run(r); err != nil || !r.Changed {
		t.Fatalf("checkOnly: %v %v", err, r.Changed)
	}
	if !strings.Contains(out.String(), "+"+b) || !strings.Contains(out.String(), "+x") {
		t.Errorf("no diff in %q", out.String())
	}
	if err := run(&task.Run{}); err == nil || !strings.Contains(err.Error(), "validate") {
		t.Fatalf("validate error %v", err)
	}
	t.Setenv("INPUT_MODE", "0600")
	if err := run(&task.Run{}); err == nil {
		t.Fatal("validate passed")
	}
	fi, _ := os.Stat(p)
	if got, _ := os.ReadFile(p); string(got) != "a\n" || fi.Mode().Perm() != 0o644 {
		t.Errorf("a failed check changed the file: %q %v", got, fi.Mode())
	}
}

func TestBackup(t *testing.T) {
	task.Out = io.Discard
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	os.WriteFile(p, []byte("a\n"), 0o640)
	t.Setenv("INPUT_PATH", p)
	t.Setenv("INPUT_BLOCK", "x")
	t.Setenv("INPUT_BACKUP", "true")
	if _, first, second := runTwice(t); !first || second {
		t.Fatalf("changed %v %v", first, second)
	}
	m, _ := filepath.Glob(p + ".*~")
	if len(m) != 1 {
		t.Fatalf("backups %q", m)
	}
	if got, _ := os.ReadFile(m[0]); string(got) != "a\n" {
		t.Errorf("backup holds %q", got)
	}
}

func TestAbsentKeepsAttrs(t *testing.T) {
	task.Out = io.Discard
	p := filepath.Join(t.TempDir(), "f")
	os.WriteFile(p, []byte("a\n"+b+"\nx\n"+e+"\n"), 0o644)
	os.Chmod(p, 0o644)
	t.Setenv("INPUT_PATH", p)
	t.Setenv("INPUT_STATE", "absent")
	t.Setenv("INPUT_MODE", "0600")
	if _, first, second := runTwice(t); !first || second {
		t.Fatalf("changed %v %v", first, second)
	}
	fi, _ := os.Stat(p)
	if got, _ := os.ReadFile(p); string(got) != "a\n" || fi.Mode().Perm() != 0o600 {
		t.Errorf("file %q mode %v", got, fi.Mode())
	}
}
