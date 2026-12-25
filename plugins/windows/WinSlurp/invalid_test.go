// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every bad src fails before WinSlurp reads anything, so the recorder sees no call.
// The work folder holds victim.txt, so a relative path that got through would be read.
func TestInvalidInputs(t *testing.T) {
	tmp := t.TempDir()
	t.Chdir(tmp)
	os.WriteFile(filepath.Join(tmp, "victim.txt"), []byte("secret"), 0o644)
	sep := string(os.PathSeparator)
	at := func(n string) string { return filepath.Join(tmp, n) }
	src := func(v string) map[string]string { return map[string]string{"src": v} }
	cases := []checktest.Case{
		{"src missing", map[string]string{}, "src is required"},
		{"src empty", src(""), "src is required"},
		{"src spaces", src("   "), "src is required"},
		{"src newline only", src("\n"), "src is required"},
		{"relative", src("victim.txt"), "the input src"},
		{"relative with a leading dash", src("-victim.txt"), "the input src"},
		{"relative injection", src("x;echo INJECTED"), "the input src"},
		{"relative subshell", src("$(echo INJECTED)"), "the input src"},
		{"relative backtick", src("x`echo INJECTED`"), "the input src"},
		{"relative quotes", src(`"x"`), "the input src"},
		{"relative pipe", src("x|echo INJECTED"), "the input src"},
		{"relative ampersand", src("x&echo INJECTED"), "the input src"},
		{"dot", src("."), "the input src"},
		{"dot dot", src(".."), "the input src"},
		{"dot dot segment", src(tmp + sep + ".." + sep + "victim.txt"), "the input src"},
		{"device CON", src(at("CON")), "the input src"},
		{"device nul.txt", src(at("nul.txt")), "the input src"},
		{"device path", src(`\\.\PhysicalDrive0`), "the input src"},
		{"long path prefix", src(`\\?\C:\Windows\win.ini`), "the input src"},
		{"alternate data stream", src(at("victim.txt") + ":hidden"), "the input src"},
		{"newline inside", src(at("a\nb")), "the input src"},
		{"tab inside", src(at("a\tb")), "the input src"},
		{"name too long", src(at(strings.Repeat("n", 256))), "the input src"},
		{"wildcard", src(at("*.txt")), "the input src"},
		{"pipe in a name", src(at("a|b")), "the input src"},
	}
	if runtime.GOOS == "windows" {
		cases = append(cases,
			checktest.Case{Name: "drive relative", Inputs: src(`C:victim.txt`), Want: "the input src"},
			checktest.Case{Name: "rooted without a drive", Inputs: src(`\Windows\win.ini`), Want: "the input src"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		rec := &recorder{system: osSystem{}}
		err := run(r, rec)
		return rec.calls, err
	})
}

// TestNUL: an environment variable cannot hold NUL; the path check refuses it anyway.
func TestNUL(t *testing.T) {
	if err := check.Path("src", "/x/a\x00b"); err == nil || !strings.Contains(err.Error(), "the input src") {
		t.Errorf("NUL: %v", err)
	}
}

// jail is the real file system under dir only, so the fuzzer never reads a device such as /dev/stdin.
type jail struct{ dir string }

func (j jail) Stat(p string) (os.FileInfo, error) {
	if !strings.HasPrefix(p, j.dir) {
		return nil, fs.ErrNotExist
	}
	return os.Stat(p)
}

func (j jail) Open(p string) (io.ReadCloser, error) {
	if !strings.HasPrefix(p, j.dir) {
		return nil, fs.ErrNotExist
	}
	return os.Open(p)
}

// FuzzInputs: any src either succeeds or fails, never counts as changed, and a refused src means no read.
func FuzzInputs(f *testing.F) {
	dir := f.TempDir()
	good := filepath.Join(dir, "good.txt")
	os.WriteFile(good, []byte("hello"), 0o644)
	for _, s := range []string{good, dir, filepath.Join(dir, "nope"), "", " ", "\n", "victim.txt", "-x", "x;echo INJECTED",
		"$(echo INJECTED)", "`", `"`, "|", "&", "..", `\\.\PhysicalDrive0`, filepath.Join(dir, "CON"), good + ":s", "a\x00b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		if strings.ContainsRune(src, 0) {
			t.Skip("an environment variable cannot hold NUL") // TestNUL covers it
		}
		task.Out = io.Discard
		t.Setenv("INPUT_SRC", src)
		v := strings.TrimSpace(src)
		verr := check.Path("src", v)
		rec := &recorder{system: jail{dir}}
		r := &task.Run{}
		err := run(r, rec)
		if r.Changed {
			t.Fatal("a run counted as changed")
		}
		if (v == "" || verr != nil) && (err == nil || len(rec.calls) > 0) {
			t.Fatalf("src %q is invalid (%v), yet the run gave %v after calls %q", src, verr, err, rec.calls)
		}
	})
}
