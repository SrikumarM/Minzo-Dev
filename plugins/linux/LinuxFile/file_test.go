// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

var allInputs = []string{"PATH", "STATE", "OWNER", "GROUP", "MODE", "SRC", "RECURSE", "FORCE", "FOLLOW",
	"MODIFICATIONTIME", "MODIFICATIONTIMEFORMAT", "ACCESSTIME", "ACCESSTIMEFORMAT", "ATTRIBUTES", "SEUSER", "SEROLE", "SETYPE", "SELEVEL"}

// try runs the task with inputs (PATH and SRC relative to dir) and returns whether it changed anything.
func try(t *testing.T, dir string, checkOnly bool, inputs ...string) (bool, error) {
	t.Helper()
	task.Out = io.Discard
	for _, k := range allInputs {
		t.Setenv("INPUT_"+k, "")
	}
	for i := 0; i < len(inputs); i += 2 {
		v := inputs[i+1]
		if inputs[i] == "PATH" || inputs[i] == "SRC" && !strings.HasPrefix(v, "rel:") {
			v = filepath.Join(dir, v)
		}
		t.Setenv("INPUT_"+inputs[i], strings.TrimPrefix(v, "rel:"))
	}
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	return r.Changed, err
}

// twice runs the task for real twice: the first must change, the second must not.
func twice(t *testing.T, dir string, inputs ...string) {
	t.Helper()
	if changed, err := try(t, dir, false, inputs...); err != nil || !changed {
		t.Fatalf("first run changed %v, %v", changed, err)
	}
	if changed, err := try(t, dir, false, inputs...); err != nil || changed {
		t.Fatalf("second run changed %v, %v", changed, err)
	}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestDirectory(t *testing.T) {
	dir := t.TempDir()
	if changed, err := try(t, dir, true, "PATH", "a/b", "STATE", "directory"); err != nil || !changed || exists(filepath.Join(dir, "a")) {
		t.Fatalf("checkOnly changed %v, %v, or made the folder", changed, err)
	}
	twice(t, dir, "PATH", "a/b", "STATE", "directory")
	if fi, err := os.Stat(filepath.Join(dir, "a/b")); err != nil || !fi.IsDir() {
		t.Fatal("no folder", err)
	}
	os.WriteFile(filepath.Join(dir, "f"), nil, 0o644)
	if _, err := try(t, dir, false, "PATH", "f", "STATE", "directory"); err == nil {
		t.Error("a file is taken for a folder")
	}
}

func TestFileAndTouch(t *testing.T) {
	dir := t.TempDir()
	if _, err := try(t, dir, false, "PATH", "f"); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("missing file: %v", err)
	}
	if changed, err := try(t, dir, true, "PATH", "f", "STATE", "touch"); err != nil || !changed || exists(filepath.Join(dir, "f")) {
		t.Fatalf("checkOnly touch changed %v, %v, or made the file", changed, err)
	}
	for range 2 {
		if changed, err := try(t, dir, false, "PATH", "f", "STATE", "touch"); err != nil || !changed {
			t.Fatalf("touch changed %v, %v", changed, err)
		}
	}
	if changed, err := try(t, dir, false, "PATH", "f"); err != nil || changed {
		t.Errorf("an existing file changed %v, %v", changed, err)
	}
	if _, err := try(t, dir, false, "PATH", ".", "STATE", "file"); err == nil {
		t.Error("a folder is taken for a file")
	}
}

func TestAbsent(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "d/e"), 0o755)
	os.WriteFile(filepath.Join(dir, "d/e/f"), nil, 0o644)
	if changed, err := try(t, dir, true, "PATH", "d", "STATE", "absent"); err != nil || !changed || !exists(filepath.Join(dir, "d/e/f")) {
		t.Fatalf("checkOnly changed %v, %v, or removed", changed, err)
	}
	twice(t, dir, "PATH", "d", "STATE", "absent")
	if exists(filepath.Join(dir, "d")) {
		t.Error("the folder is still there")
	}
	t.Setenv("INPUT_STATE", "absent")
	for _, p := range []string{"/", "."} {
		t.Setenv("INPUT_PATH", p)
		if err := run(&task.Run{CheckOnly: true}); err == nil {
			t.Errorf("absent accepts %s", p)
		}
	}
}

func TestLink(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(dir, "b"), []byte("b"), 0o644)
	if err := os.Symlink("a", filepath.Join(dir, "probe")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	twice(t, dir, "PATH", "l", "STATE", "link", "SRC", "rel:a")
	twice(t, dir, "PATH", "l", "STATE", "link", "SRC", "rel:b")
	if cur, _ := os.Readlink(filepath.Join(dir, "l")); cur != "b" {
		t.Errorf("the link points to %q", cur)
	}
	os.WriteFile(filepath.Join(dir, "f"), nil, 0o644)
	if _, err := try(t, dir, false, "PATH", "f", "STATE", "link", "SRC", "rel:a"); err == nil || !strings.Contains(err.Error(), "force") {
		t.Errorf("a file is replaced without force: %v", err)
	}
	twice(t, dir, "PATH", "f", "STATE", "link", "SRC", "rel:a", "FORCE", "true")
	if b, _ := os.ReadFile(filepath.Join(dir, "f")); string(b) != "a" {
		t.Errorf("f reads %q through the link", b)
	}
}

func TestHardLink(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(dir, "f"), []byte("f"), 0o644)
	twice(t, dir, "PATH", "h", "STATE", "hard", "SRC", "a")
	if _, err := try(t, dir, false, "PATH", "f", "STATE", "hard", "SRC", "a"); err == nil {
		t.Error("another file is replaced without force")
	}
	twice(t, dir, "PATH", "f", "STATE", "hard", "SRC", "a", "FORCE", "true")
	af, _ := os.Stat(filepath.Join(dir, "a"))
	ff, _ := os.Stat(filepath.Join(dir, "f"))
	if !os.SameFile(af, ff) {
		t.Error("f is not a hard link to a")
	}
	if _, err := try(t, dir, false, "PATH", "x", "STATE", "hard", "SRC", "nope"); err == nil {
		t.Error("a missing target is accepted")
	}
}

func TestMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes only")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	os.WriteFile(p, nil, 0o600)
	if changed, err := try(t, dir, true, "PATH", "f", "MODE", "0640"); err != nil || !changed {
		t.Fatalf("checkOnly changed %v, %v", changed, err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatal("checkOnly changed the mode")
	}
	twice(t, dir, "PATH", "f", "MODE", "0640")
	twice(t, dir, "PATH", "d", "STATE", "directory", "MODE", "2775")
	if fi, _ := os.Stat(filepath.Join(dir, "d")); fi.Mode()&modeBits != 0o775|fs.ModeSetgid {
		t.Errorf("folder mode %v", fi.Mode())
	}
	os.MkdirAll(filepath.Join(dir, "t/u"), 0o755)
	os.WriteFile(filepath.Join(dir, "t/u/f"), nil, 0o644)
	twice(t, dir, "PATH", "t", "STATE", "directory", "MODE", "0750", "RECURSE", "true")
	if fi, _ := os.Stat(filepath.Join(dir, "t/u/f")); fi.Mode().Perm() != 0o750 {
		t.Errorf("recurse left mode %v", fi.Mode())
	}
}

func TestOwner(t *testing.T) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		t.Skip("needs root on Linux")
	}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "t/u"), 0o755)
	os.WriteFile(filepath.Join(dir, "t/u/f"), nil, 0o644)
	os.Symlink("u/f", filepath.Join(dir, "t/l"))
	twice(t, dir, "PATH", "t", "STATE", "directory", "OWNER", "1", "GROUP", "2", "RECURSE", "true")
	for _, p := range []string{"t", "t/u", "t/u/f", "t/l"} {
		fi, _ := os.Lstat(filepath.Join(dir, p))
		if uid, gid, _ := textfile.Owner(fi); uid != 1 || gid != 2 {
			t.Errorf("%s owner %d:%d", p, uid, gid)
		}
	}
	twice(t, dir, "PATH", "t/u/f", "OWNER", "root")
	if _, err := try(t, dir, false, "PATH", "t", "OWNER", "no-such-user"); err == nil {
		t.Error("an unknown user is accepted")
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "f"), nil, 0o644)
	tests := []struct {
		inputs []string
		want   string
	}{
		{[]string{"STATE", "file"}, "path is required"},
		{[]string{"PATH", "l", "STATE", "link"}, "src is required"},
		{[]string{"PATH", "f", "SRC", "a"}, "only for the states link"},
		{[]string{"PATH", "f", "RECURSE", "true"}, "only for the state directory"},
		{[]string{"PATH", "l", "STATE", "link", "SRC", "a", "MODE", "0644"}, "does not apply"},
		{[]string{"PATH", "f", "MODE", "u+x"}, "not an octal mode"},
		{[]string{"PATH", "f", "MODE", "17777"}, "not an octal mode"},
		{[]string{"PATH", "f", "STATE", "gone"}, "not one of"},
	}
	for _, tt := range tests {
		if _, err := try(t, dir, false, tt.inputs...); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%v: error %v, want %q", tt.inputs, err, tt.want)
		}
	}
}

func TestParseMode(t *testing.T) {
	for in, want := range map[string]fs.FileMode{"0644": 0o644, "755": 0o755, "4755": 0o755 | fs.ModeSetuid, "1777": 0o777 | fs.ModeSticky} {
		m, err := parseMode(in)
		if err != nil || m != want {
			t.Errorf("parseMode(%q) = %v, %v", in, m, err)
		}
		if got := octal(m); got != uint32(mustOct(in)) {
			t.Errorf("octal(%v) = %o", m, got)
		}
	}
}

func mustOct(s string) uint64 {
	var n uint64
	for _, c := range s {
		n = n*8 + uint64(c-'0')
	}
	return n
}

func TestTouchExisting(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "d"), 0o755)
	if changed, err := try(t, dir, false, "PATH", "d", "STATE", "touch"); err != nil || !changed {
		t.Errorf("touch on a folder changed %v, %v", changed, err)
	}
}

func TestRecurseThroughLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes only")
	}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "real/u"), 0o755)
	os.WriteFile(filepath.Join(dir, "real/u/f"), nil, 0o644)
	if err := os.Symlink("real", filepath.Join(dir, "l")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	twice(t, dir, "PATH", "l", "STATE", "directory", "MODE", "0750", "RECURSE", "true")
	for _, p := range []string{"real/u", "real/u/f"} {
		if fi, _ := os.Stat(filepath.Join(dir, p)); fi.Mode().Perm() != 0o750 {
			t.Errorf("%s mode %v", p, fi.Mode())
		}
	}
}

func TestOwnerKeepsSetuid(t *testing.T) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		t.Skip("needs root on Linux")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "tool")
	os.WriteFile(p, nil, 0o755)
	os.Chmod(p, 0o755|fs.ModeSetuid)
	twice(t, dir, "PATH", "tool", "OWNER", "1", "MODE", "4755")
	if fi, _ := os.Stat(p); fi.Mode()&modeBits != 0o755|fs.ModeSetuid {
		t.Errorf("mode %v after the owner changed", fi.Mode())
	}
}

func mtime(t *testing.T, p string) time.Time {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.ModTime()
}

func TestTimes(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	os.WriteFile(p, nil, 0o644)
	want := time.Date(2020, 1, 2, 15, 4, 5, 0, time.Local)
	if changed, err := try(t, dir, true, "PATH", "f", "MODIFICATIONTIME", "202001021504.05"); err != nil || !changed || mtime(t, p).Equal(want) {
		t.Fatalf("checkOnly changed %v, %v, or set the time", changed, err)
	}
	twice(t, dir, "PATH", "f", "MODIFICATIONTIME", "202001021504.05")
	if got := mtime(t, p); !got.Equal(want) {
		t.Errorf("mtime %v, want %v", got, want)
	}
	twice(t, dir, "PATH", "f", "ACCESSTIME", "2021-03-04 05:06:07 +0000", "ACCESSTIMEFORMAT", "%Y-%m-%d %H:%M:%S %z")
	fi, _ := os.Stat(p)
	if a, m := fileTimes(fi); runtime.GOOS == "linux" && !a.Equal(time.Date(2021, 3, 4, 5, 6, 7, 0, time.UTC)) || !m.Equal(want) {
		t.Errorf("times %v %v", a, m)
	}
	for range 2 {
		if changed, err := try(t, dir, false, "PATH", "f", "MODIFICATIONTIME", "now"); err != nil || !changed {
			t.Errorf("now changed %v, %v", changed, err)
		}
	}
	// touch with both times kept creates a missing file once, then changes nothing
	twice(t, dir, "PATH", "g", "STATE", "touch", "MODIFICATIONTIME", "preserve", "ACCESSTIME", "preserve")
	twice(t, dir, "PATH", "d", "STATE", "directory", "MODIFICATIONTIME", "200001010000.00")
	twice(t, dir, "PATH", "h", "STATE", "touch", "MODIFICATIONTIME", "200001010000.00", "ACCESSTIME", "200001010000.00")
	if got := mtime(t, filepath.Join(dir, "h")); got.Year() != 2000 {
		t.Errorf("touch set mtime %v", got)
	}
}

func TestStrftime(t *testing.T) {
	for _, c := range []struct{ format, value string }{
		{"", "202612251030.59"},
		{"%Y-%m-%dT%H:%M:%S%z", "2026-12-25T10:30:59+0100"},
		{"%d/%b/%Y:%H:%M:%S", "25/Dec/2026:10:30:59"},
		{"%a, %d %B %y %I.%M.%S %p %Z", "Fri, 25 December 26 10.30.59 AM UTC"},
		{"%Y %j %H_%M_%S %%", "2026 359 10_30_59 %"},
		{"%A %d-%m-%Y %H%M%S", "Friday 25-12-2026 103059"},
	} {
		layout, err := strftime("f", c.format)
		if err != nil {
			t.Errorf("%q: %v", c.format, err)
			continue
		}
		got, err := time.Parse(layout, c.value)
		if err != nil || got.Year() != 2026 || got.Month() != 12 || got.Day() != 25 || got.Minute() != 30 || got.Second() != 59 {
			t.Errorf("%q %q gave %v, %v", c.format, c.value, got, err)
		}
	}
	for _, f := range []string{"%Q", "%", "%Y x", "2006", "%Y%m%d Jan", "%Y\n", "%Y;%m"} {
		if _, err := strftime("f", f); err == nil {
			t.Errorf("%q is accepted", f)
		}
	}
}

func TestFollow(t *testing.T) {
	dir := t.TempDir()
	f, l := filepath.Join(dir, "f"), filepath.Join(dir, "l")
	os.WriteFile(f, nil, 0o644)
	if err := os.Symlink("f", l); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	for _, st := range []string{"file", "directory"} {
		if _, err := try(t, dir, false, "PATH", "l", "STATE", st, "FOLLOW", "false"); err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("%s with follow false on a link: %v", st, err)
		}
	}
	// follow (the default) sets the target's time; follow false the link's own
	twice(t, dir, "PATH", "l", "MODIFICATIONTIME", "201001010000.00")
	if mtime(t, f).Year() != 2010 || mtime(t, l).Year() == 2010 {
		t.Errorf("follow: target %v link %v", mtime(t, f), mtime(t, l))
	}
	if runtime.GOOS == "linux" {
		twice(t, dir, "PATH", "l", "STATE", "touch", "FOLLOW", "false", "MODIFICATIONTIME", "200501010000.00", "ACCESSTIME", "preserve")
		if mtime(t, l).Year() != 2005 || mtime(t, f).Year() != 2010 {
			t.Errorf("follow false: target %v link %v", mtime(t, f), mtime(t, l))
		}
		twice(t, dir, "PATH", "l", "STATE", "link", "SRC", "rel:f", "MODIFICATIONTIME", "200601010000.00")
		if mtime(t, l).Year() != 2006 || mtime(t, f).Year() != 2010 {
			t.Errorf("link state: target %v link %v", mtime(t, f), mtime(t, l))
		}
	}
	// touch through a link whose target is missing creates the target
	os.Symlink("new", filepath.Join(dir, "dangling"))
	if changed, err := try(t, dir, false, "PATH", "dangling", "STATE", "touch"); err != nil || !changed || !exists(filepath.Join(dir, "new")) {
		t.Errorf("touch through a dangling link changed %v, %v", changed, err)
	}
}

func TestAttributes(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	os.WriteFile(p, nil, 0o644)
	if _, err := getFlags(p); errors.Is(err, errUnsupported) {
		// the input is left out with a warning, and nothing counts as changed
		if changed, err := try(t, dir, false, "PATH", "f", "ATTRIBUTES", "+A"); err != nil || changed {
			t.Errorf("unsupported attributes changed %v, %v", changed, err)
		}
		t.Skip("the file system here has no chattr attributes")
	} else if err != nil {
		t.Fatal(err)
	}
	if changed, err := try(t, dir, true, "PATH", "f", "ATTRIBUTES", "+A"); err != nil || !changed {
		t.Fatalf("checkOnly changed %v, %v", changed, err)
	}
	if cur, _ := getFlags(p); cur&flagBits['A'] != 0 {
		t.Fatal("checkOnly set the flag")
	}
	twice(t, dir, "PATH", "f", "ATTRIBUTES", "+A")
	if cur, _ := getFlags(p); cur&flagBits['A'] == 0 {
		t.Error("A is not set")
	}
	twice(t, dir, "PATH", "f", "ATTRIBUTES", "-A")
	os.MkdirAll(filepath.Join(dir, "d/e"), 0o755)
	twice(t, dir, "PATH", "d", "STATE", "directory", "ATTRIBUTES", "+A", "RECURSE", "true")
	if cur, _ := getFlags(filepath.Join(dir, "d/e")); cur&flagBits['A'] == 0 {
		t.Error("recurse left the flag off")
	}
}

func TestFlagSpec(t *testing.T) {
	a, i, e := flagBits['A'], flagBits['i'], flagBits['e']
	for _, c := range []struct {
		in       string
		cur, out uint32
	}{{"+A", e, e | a}, {"-A", a | i, i}, {"=i", a | e, i | e}, {"A", i, a}, {"=", a | i | e, e}} {
		f, err := parseFlags(c.in)
		if err != nil || f.apply(c.cur) != c.out {
			t.Errorf("%q on %x: %v, %v", c.in, c.cur, f, err)
		}
	}
	if letters(a|i) != "Ai" || letters(0) != "none" {
		t.Error(letters(a | i))
	}
}

func TestSELinuxOff(t *testing.T) {
	if _, err := os.Stat("/sys/fs/selinux/enforce"); err == nil {
		t.Skip("SELinux is enabled here")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "f"), nil, 0o644)
	if changed, err := try(t, dir, false, "PATH", "f", "SETYPE", "tmp_t", "SELEVEL", "s0:c1,c2"); err != nil || changed {
		t.Errorf("without SELinux changed %v, %v", changed, err)
	}
}
