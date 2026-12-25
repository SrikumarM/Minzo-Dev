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
		name, before string
		inputs       map[string]string
		after        string
	}{
		{"replace the last match", "a\nPort 22\nPort 23\n", map[string]string{"LINE": "Port 2222", "REGEXP": "^#?Port "}, "a\nPort 22\nPort 2222\n"},
		{"line present already", "a\nb\n", map[string]string{"LINE": "b"}, "a\nb\n"},
		{"append at the end", "a\nb", map[string]string{"LINE": "c"}, "a\nb\nc"},
		{"no regexp match appends", "a\n", map[string]string{"LINE": "x=1", "REGEXP": "^x="}, "a\nx=1\n"},
		{"insert after the last match", "[s]\nk=1\n[t]\n", map[string]string{"LINE": "k=2", "INSERTAFTER": `^\[s\]`}, "[s]\nk=2\nk=1\n[t]\n"},
		{"insert before", "a\nb\n", map[string]string{"LINE": "x", "INSERTBEFORE": "^b"}, "a\nx\nb\n"},
		{"insert at the top", "a\n", map[string]string{"LINE": "x", "INSERTBEFORE": "BOF"}, "x\na\n"},
		{"indent kept", "a\n", map[string]string{"LINE": "    listen 80;"}, "a\n    listen 80;\n"},
		{"crlf kept", "a\r\nb\r\n", map[string]string{"LINE": "c"}, "a\r\nb\r\nc\r\n"},
		{"mixed endings: a CRLF line is removed", "a\nb\r\n", map[string]string{"STATE": "absent", "LINE": "b"}, "a\n"},
		{"mixed endings: a CRLF line is found", "a\nb\r\n", map[string]string{"LINE": "b"}, "a\nb\r\n"},
		{"absent by regexp", "a\n#x\nx=1\nx=2\n", map[string]string{"STATE": "absent", "REGEXP": "^x="}, "a\n#x\n"},
		{"absent by line", "a\nb\na\n", map[string]string{"STATE": "absent", "LINE": "a"}, "b\n"},
		{"pattern spaces kept", "ListenBackLog 5\nListen 80\nListenX\n", map[string]string{"LINE": "Listen 8080", "REGEXP": "^Listen "}, "ListenBackLog 5\nListen 8080\nListenX\n"},
		{"create", "", map[string]string{"LINE": "x", "CREATE": "true"}, "x\n"},
		{"searchString replaces the last line holding it", "a\nPort 22\nPort 23\n", map[string]string{"LINE": "Port 2222", "SEARCHSTRING": "Port "}, "a\nPort 22\nPort 2222\n"},
		{"searchString is plain text", "x.y=1\nxzy=2\n", map[string]string{"LINE": "x.y=3", "SEARCHSTRING": "x.y"}, "x.y=3\nxzy=2\n"},
		{"searchString not found appends", "a\n", map[string]string{"LINE": "k=1", "SEARCHSTRING": "k="}, "a\nk=1\n"},
		{"absent by searchString", "a.b\naxb\na.b=2\n", map[string]string{"STATE": "absent", "SEARCHSTRING": "a.b"}, "axb\n"},
		{"firstmatch replaces the first match", "Port 1\nPort 2\n", map[string]string{"LINE": "Port 9", "REGEXP": "^Port ", "FIRSTMATCH": "true"}, "Port 9\nPort 2\n"},
		{"firstmatch inserts after the first match", "[s]\nk=1\n[s]\n", map[string]string{"LINE": "k=2", "INSERTAFTER": `^\[s\]`, "FIRSTMATCH": "true"}, "[s]\nk=2\nk=1\n[s]\n"},
		{"firstmatch inserts before the first match", "a\nb\na\n", map[string]string{"LINE": "x", "INSERTBEFORE": "^a", "FIRSTMATCH": "true"}, "x\na\nb\na\n"},
		{"firstmatch with BOF", "a\n", map[string]string{"LINE": "x", "INSERTBEFORE": "BOF", "FIRSTMATCH": "true"}, "x\na\n"},
		{"backrefs expand the groups", "listen 80\n", map[string]string{"LINE": "listen ${1} ssl", "REGEXP": `^listen (\d+)$`, "BACKREFS": "true"}, "listen 80 ssl\n"},
		{"backrefs named group", "user=bob\n", map[string]string{"LINE": "owner=${who}", "REGEXP": `^user=(?P<who>\w+)`, "BACKREFS": "true"}, "owner=bob\n"},
		{"backrefs without a match leaves the file", "a\n", map[string]string{"LINE": "y${1}", "REGEXP": `^x(\d)`, "BACKREFS": "true"}, "a\n"},
		{"backrefs off keeps the dollar", "a=1\n", map[string]string{"LINE": "a=$1", "REGEXP": `^a=`}, "a=$1\n"},
		{"insert ignored when the line is elsewhere", "x\n[s]\n", map[string]string{"LINE": "x", "INSERTAFTER": `^\[s\]`}, "x\n[s]\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "demo.conf")
			if tt.before != "" || tt.inputs["CREATE"] == "" {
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

func TestBackup(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	dir := t.TempDir()
	p := filepath.Join(dir, "demo.conf")
	os.WriteFile(p, []byte("a\n"), 0o644)
	t.Setenv("INPUT_PATH", p)
	t.Setenv("INPUT_LINE", "b")
	t.Setenv("INPUT_BACKUP", "true")
	if err := run(&task.Run{}); err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(p + ".*~")
	if len(matches) != 1 {
		t.Fatalf("backups %v", matches)
	}
	if b, _ := os.ReadFile(matches[0]); string(b) != "a\n" {
		t.Errorf("backup holds %q", b)
	}
	if !strings.Contains(out.String(), "variable=backupFile;isOutput=true]"+matches[0]) {
		t.Errorf("no backupFile output in %q", out.String())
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
		{"path required", map[string]string{"LINE": "x"}, "path is required"},
		{"line required", map[string]string{"PATH": "f"}, "line is required"},
		{"absent needs something", map[string]string{"PATH": "f", "STATE": "absent"}, "line, regexp or searchString"},
		{"missing file", map[string]string{"PATH": "nope", "LINE": "x"}, "does not exist"},
		{"bad regexp", map[string]string{"PATH": "f", "LINE": "x", "REGEXP": "("}, "not a valid"},
		{"both positions", map[string]string{"PATH": "f", "LINE": "x", "INSERTAFTER": "a", "INSERTBEFORE": "b"}, "not both"},
		{"bad state", map[string]string{"PATH": "f", "LINE": "x", "STATE": "gone"}, "not one of"},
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

// setup writes before to a file in a new folder and points the path input at it.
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

func TestMode(t *testing.T) {
	task.Out = io.Discard
	p := setup(t, "a\n", 0o644, map[string]string{"LINE": "a", "MODE": "0600"})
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
	t.Setenv("INPUT_MODE", "g+r,o-rwx")
	twice(t)
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v, want 0640", fi.Mode())
	}
}

func TestCreateWithModeAndFolders(t *testing.T) {
	task.Out = io.Discard
	p := filepath.Join(t.TempDir(), "new", "deep", "demo.conf")
	t.Setenv("INPUT_PATH", p)
	t.Setenv("INPUT_LINE", "secret=1")
	t.Setenv("INPUT_CREATE", "true")
	t.Setenv("INPUT_MODE", "0600")
	r := &task.Run{CheckOnly: true}
	if err := run(r); err != nil || !r.Changed {
		t.Fatalf("checkOnly changed %v, %v", r.Changed, err)
	}
	if _, err := os.Stat(filepath.Dir(p)); err == nil {
		t.Fatal("checkOnly made the folder")
	}
	twice(t)
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("new file %v, %v; want mode 0600", fi, err)
	}
	if b, _ := os.ReadFile(p); string(b) != "secret=1\n" {
		t.Errorf("new file holds %q", b)
	}
}

func TestCreateThroughDanglingLink(t *testing.T) {
	task.Out = io.Discard
	dir := t.TempDir()
	target, link := filepath.Join(dir, "target.conf"), filepath.Join(dir, "link.conf")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	t.Setenv("INPUT_PATH", link)
	t.Setenv("INPUT_LINE", "x")
	t.Setenv("INPUT_CREATE", "true")
	t.Setenv("INPUT_MODE", "0640")
	twice(t)
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("the link is gone: %v, %v", fi, err)
	}
	if fi, err := os.Stat(target); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("target %v, %v; want mode 0640", fi, err)
	}
}

func TestOwner(t *testing.T) {
	task.Out = io.Discard
	if os.Geteuid() != 0 {
		t.Skip("changing the owner needs root")
	}
	p := setup(t, "a\n", 0o644, map[string]string{"LINE": "b", "OWNER": "65534", "GROUP": "65534"})
	twice(t)
	fi, _ := os.Stat(p)
	if uid, gid, _ := textfile.Owner(fi); uid != 65534 || gid != 65534 {
		t.Errorf("owner %d:%d, want 65534:65534", uid, gid)
	}
	if b, _ := os.ReadFile(p); string(b) != "a\nb\n" {
		t.Errorf("file holds %q", b)
	}
}

func TestValidate(t *testing.T) {
	task.Out = io.Discard
	p := setup(t, "a\n", 0o644, map[string]string{"LINE": "x=1", "VALIDATE": "grep -q ^x=1$ %s"})
	twice(t)
	if b, _ := os.ReadFile(p); string(b) != "a\nx=1\n" {
		t.Errorf("file holds %q", b)
	}

	p = setup(t, "a\n", 0o644, map[string]string{"LINE": "y=1", "VALIDATE": "grep -q ^x=1$ %s", "MODE": "0600"})
	r := &task.Run{CheckOnly: true}
	if err := run(r); err != nil || !r.Changed {
		t.Fatalf("checkOnly does not run the check: changed %v, %v", r.Changed, err)
	}
	r = &task.Run{}
	if err := run(r); err == nil || !strings.Contains(err.Error(), "rejected") || r.Changed {
		t.Fatalf("a refused text: error %v, changed %v", err, r.Changed)
	}
	if b, _ := os.ReadFile(p); string(b) != "a\n" {
		t.Errorf("a refused text was written: %q", b)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o644 {
		t.Errorf("a refused text still set the mode %v", fi.Mode())
	}
}

func TestDiff(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	setup(t, "a\nb\n", 0o644, map[string]string{"LINE": "c", "REGEXP": "^b", "DIFF": "true"})
	if err := run(&task.Run{CheckOnly: true}); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "-b\n") || !strings.Contains(s, "+c\n") {
		t.Errorf("no diff in %q", s)
	}
}

func TestFound(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	setup(t, "x=1\na\nx=2\n", 0o644, map[string]string{"STATE": "absent", "REGEXP": "^x="})
	if err := run(&task.Run{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "variable=found;isOutput=true]2\n") {
		t.Errorf("no found=2 in %q", out.String())
	}
}

// TestUnsafeWrites writes a file whose folder refuses new files, which only a write in place can do.
func TestUnsafeWrites(t *testing.T) {
	task.Out = io.Discard
	if os.Geteuid() == 0 {
		t.Skip("root may create files in any folder")
	}
	p := setup(t, "a\n", 0o666, map[string]string{"LINE": "b"})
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
	if b, _ := os.ReadFile(p); string(b) != "a\nb\n" {
		t.Errorf("file holds %q", b)
	}
}

// TestAttributesThroughLink sets chattr flags on the file a link points to, not on the link.
func TestAttributesThroughLink(t *testing.T) {
	task.Out = io.Discard
	target := setup(t, "a=1\n", 0o644, map[string]string{"LINE": "b", "ATTRIBUTES": "+A"})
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
