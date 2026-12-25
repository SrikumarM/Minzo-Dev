// SPDX-License-Identifier: Apache-2.0

package textfile

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	for _, in := range []string{"", "\n", "a", "a\n", "a\nb", "a\nb\n", "a\r\nb\r\n", "a\r\nb", "\xEF\xBB\xBFx\ny\n", "\n\n",
		"a\r\nb\nc\r\n", "a\nb\r\n", "a\r\nb\r"} {
		if got := string(Parse([]byte(in)).Bytes()); got != in {
			t.Errorf("round trip %q gives %q", in, got)
		}
	}
}

func TestParse(t *testing.T) {
	d := Parse([]byte("\xEF\xBB\xBFone\r\ntwo\r\n"))
	if !d.BOM || d.EOL != "\r\n" || !d.FinalEOL || !slices.Equal(d.Lines, []string{"one", "two"}) {
		t.Errorf("Parse = %+v", d)
	}
	d.Lines = append(d.Lines, "three")
	if got := string(d.Bytes()); got != "\xEF\xBB\xBFone\r\ntwo\r\nthree\r\n" {
		t.Errorf("Bytes = %q", got)
	}
	d = Parse(nil)
	d.Lines = []string{"new"}
	if got := string(d.Bytes()); got != "new\n" {
		t.Errorf("a new file gets a final newline: %q", got)
	}
	d = Parse([]byte("a\r\nb"))
	d.SetText(strings.ReplaceAll(d.Text(), "b", "c"))
	if got := string(d.Bytes()); got != "a\r\nc" {
		t.Errorf("SetText = %q", got)
	}
}

func TestMixedEndings(t *testing.T) {
	d := Parse([]byte("a\nb\r\nc\n"))
	if !d.Mixed || d.EOL != "\n" || !slices.Equal(d.Lines, []string{"a", "b", "c"}) {
		t.Fatalf("Parse = %+v", d)
	}
	d.Lines = slices.Delete(d.Lines, 2, 3)
	if got := string(d.Bytes()); got != "a\nb\n" {
		t.Errorf("a changed mixed file gets one ending: %q", got)
	}
	d = Parse([]byte("a\r\nb\r\nc\n"))
	d.Mixed = false
	if got := string(d.Bytes()); got != "a\r\nb\r\nc\r\n" {
		t.Errorf("Mixed false writes every ending: %q", got)
	}
	// An edited mixed file takes the ending most lines have, not the first line's.
	d = Parse([]byte("a\nb\r\nc\r\nd\r\n"))
	d.Lines = append(d.Lines, "x")
	if got := string(d.Bytes()); got != "a\r\nb\r\nc\r\nd\r\nx\r\n" {
		t.Errorf("mostly CRLF: %q", got)
	}
}

func TestWriteAndBackup(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "demo.conf")
	if d, err := Read(p); err != nil || d.Exists {
		t.Fatalf("Read of a missing file = %+v, %v", d, err)
	}
	if err := Write(p, []byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(p, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bak, err := Backup(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(p, []byte("two\n")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(bak); string(b) != "one\n" || !strings.HasSuffix(bak, "~") {
		t.Errorf("backup %s holds %q", bak, b)
	}
	if b, _ := os.ReadFile(p); string(b) != "two\n" {
		t.Errorf("file holds %q", b)
	}
	if runtime.GOOS != "windows" {
		for _, f := range []string{p, bak} {
			if fi, _ := os.Stat(f); fi.Mode().Perm() != 0o600 {
				t.Errorf("%s mode %v, want 0600", f, fi.Mode())
			}
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

func TestWriteKeepsLink(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "real"), filepath.Join(dir, "link")
	os.WriteFile(target, []byte("a\n"), 0o644)
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	if err := Write(link, []byte("b\n")); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
	if b, _ := os.ReadFile(target); string(b) != "b\n" {
		t.Errorf("target holds %q", b)
	}
}

func TestWriteKeepsDanglingLink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Symlink(filepath.Join("conf", "app.conf"), link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	os.Mkdir(filepath.Join(dir, "conf"), 0o755)
	if err := Write(link, []byte("b\n")); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "conf", "app.conf")); string(b) != "b\n" {
		t.Errorf("target holds %q", b)
	}
}

// A relative target is taken from the folder's real place, as the kernel does, not from the path as written.
func TestWriteDanglingLinkThroughLinkedFolder(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"real/conf", "real/shared", "shared"} {
		os.MkdirAll(filepath.Join(dir, d), 0o755)
	}
	if err := os.Symlink("real/conf", filepath.Join(dir, "etc")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	os.Symlink("../shared/app.conf", filepath.Join(dir, "real", "conf", "link"))
	unrelated := filepath.Join(dir, "shared", "app.conf")
	os.WriteFile(unrelated, []byte("keep\n"), 0o644)
	if err := Write(filepath.Join(dir, "etc", "link"), []byte("new\n")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(unrelated); string(b) != "keep\n" {
		t.Errorf("an unrelated file was written: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "real", "shared", "app.conf")); string(b) != "new\n" {
		t.Errorf("the link's real target holds %q", b)
	}
}

func TestPosition(t *testing.T) {
	lines := []string{"a", "x=1", "b", "x=2", "c"}
	tests := []struct {
		after, before string
		want          int
	}{
		{"", "", 5}, {"EOF", "", 5}, {"", "BOF", 0}, {"^x=", "", 4}, {"", "^x=", 3}, {"^nope", "", 5}, {"", "^nope", 5},
	}
	for _, tt := range tests {
		if got, err := Position(lines, tt.after, tt.before); err != nil || got != tt.want {
			t.Errorf("Position(%q, %q) = %d, %v, want %d", tt.after, tt.before, got, err, tt.want)
		}
	}
	if _, err := Position(lines, "a", "b"); err == nil {
		t.Error("both insertAfter and insertBefore are accepted")
	}
	if _, err := Position(lines, "(", ""); err == nil {
		t.Error("a bad expression is accepted")
	}
}

func TestWriteKeepsOwner(t *testing.T) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		t.Skip("needs root on Linux")
	}
	p := filepath.Join(t.TempDir(), "f")
	os.WriteFile(p, []byte("a\n"), 0o640)
	os.Chown(p, 1, 2)
	if err := Write(p, []byte("b\n")); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(p)
	if uid, gid, _ := Owner(fi); uid != 1 || gid != 2 || fi.Mode().Perm() != 0o640 {
		t.Errorf("owner %d:%d mode %v", uid, gid, fi.Mode())
	}
}
