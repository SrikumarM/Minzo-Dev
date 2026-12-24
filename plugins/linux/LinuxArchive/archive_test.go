// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// tree makes dir/app with files, a sub folder, things to exclude and, where the OS allows, a link
// pointing outside the paths. It returns whether the link was made.
func tree(t *testing.T, dir string) bool {
	t.Helper()
	old := time.Date(2026, 1, 2, 3, 4, 5, 600_000_000, time.UTC) // a fraction, to prove times are cut to seconds
	for name, body := range map[string]string{"app/a.txt": "alpha\n", "app/sub/b.txt": "beta\n", "app/sub/c.log": "log\n",
		"app/cache/x.bin": "x", "app/empty/.keep": "", "other.txt": "outside\n"} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(p, old, old)
	}
	return os.Symlink(filepath.Join(dir, "other.txt"), filepath.Join(dir, "app", "link")) == nil
}

func setInputs(t *testing.T, dir string, kv ...string) {
	t.Helper()
	for i := 0; i+1 < len(kv); i += 2 {
		t.Setenv("INPUT_"+kv[i], strings.ReplaceAll(kv[i+1], "{dir}", dir))
	}
}

// try runs the task and returns changed.
func try(t *testing.T, checkOnly bool) bool {
	t.Helper()
	r := &task.Run{CheckOnly: checkOnly}
	if err := run(r); err != nil {
		t.Fatal(err)
	}
	return r.Changed
}

func names(t *testing.T, p, format string) []string {
	t.Helper()
	es, err := readArchive(p, format)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.name)
	}
	return out
}

func TestFormats(t *testing.T) {
	task.Out = io.Discard
	for _, c := range []struct{ dest, format, want string }{
		{"out.tar.gz", "", "tgz"}, {"out.TGZ", "auto", "tgz"}, {"out.tar", "", "tar"}, {"out.zip", "", "zip"},
		{"out.bin", "zip", "zip"}, {"out.dat", "tar", "tar"}, {"out.tgz", "tgz", "tgz"},
	} {
		t.Run(c.dest, func(t *testing.T) {
			dir := t.TempDir()
			linked := tree(t, dir)
			dest := filepath.Join(dir, c.dest)
			setInputs(t, dir, "PATHS", "{dir}/app\n{dir}/other.txt", "DEST", dest, "FORMAT", c.format, "EXCLUDE", "*.log\ncache")

			if !try(t, true) {
				t.Fatal("checkOnly: changed false for a missing archive")
			}
			if _, err := os.Stat(dest); err == nil {
				t.Fatal("checkOnly wrote the archive")
			}
			if !try(t, false) {
				t.Fatal("first run: changed false")
			}
			if try(t, false) || try(t, true) {
				t.Fatal("second run: changed true")
			}
			want := []string{"app", "app/a.txt", "app/empty", "app/empty/.keep", "app/sub", "app/sub/b.txt", "other.txt"}
			if linked {
				want = []string{"app", "app/a.txt", "app/empty", "app/empty/.keep", "app/link", "app/sub", "app/sub/b.txt", "other.txt"}
			}
			if got := names(t, dest, c.want); !slices.Equal(got, want) {
				t.Errorf("entries %q, want %q", got, want)
			}
			es, _ := readArchive(dest, c.want)
			for _, e := range es {
				if e.name == "app/link" && (e.mode.Type() != fs.ModeSymlink || e.link != filepath.Join(dir, "other.txt")) {
					t.Errorf("link stored as %v %q", e.mode, e.link)
				}
				if e.name == "app/a.txt" && e.mtime != time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Unix() {
					t.Errorf("mtime %d not kept", e.mtime)
				}
			}
			if left, _ := filepath.Glob(filepath.Join(dir, ".*.tmp")); len(left) > 0 {
				t.Errorf("temporary files left: %q", left)
			}
		})
	}
}

// Each change of the content listing makes a new archive, and only once.
func TestChanges(t *testing.T) {
	task.Out = io.Discard
	for _, c := range []struct {
		name   string
		change func(dir string) error
	}{
		{"same size, new content, same time", func(dir string) error {
			p := filepath.Join(dir, "app", "a.txt")
			fi, _ := os.Stat(p)
			if err := os.WriteFile(p, []byte("ALPHA\n"), 0o644); err != nil {
				return err
			}
			return os.Chtimes(p, fi.ModTime(), fi.ModTime())
		}},
		{"new time", func(dir string) error {
			now := time.Now()
			return os.Chtimes(filepath.Join(dir, "app", "a.txt"), now, now)
		}},
		{"new file", func(dir string) error { return os.WriteFile(filepath.Join(dir, "app", "new.txt"), nil, 0o644) }},
		{"file gone", func(dir string) error { return os.Remove(filepath.Join(dir, "app", "sub", "b.txt")) }},
		{"archive not an archive", func(dir string) error { return os.WriteFile(filepath.Join(dir, "out.tgz"), []byte("junk"), 0o644) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			tree(t, dir)
			setInputs(t, dir, "PATHS", "{dir}/app", "DEST", "{dir}/out.tgz")
			try(t, false)
			if err := c.change(dir); err != nil {
				t.Fatal(err)
			}
			if !try(t, true) || !try(t, false) {
				t.Fatal("the change was not seen")
			}
			if try(t, false) {
				t.Fatal("second run: changed true")
			}
		})
	}
}

func TestMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no mode bits")
	}
	task.Out = io.Discard
	dir := t.TempDir()
	tree(t, dir)
	setInputs(t, dir, "PATHS", "{dir}/app", "DEST", "{dir}/out.tar")
	try(t, false)
	if fi, _ := os.Stat(filepath.Join(dir, "out.tar")); fi.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v, want the default 0644", fi.Mode())
	}
	t.Setenv("INPUT_MODE", "0600")
	before := negtest.Snapshot(t, filepath.Join(dir, "app"))
	if !try(t, true) || !try(t, false) || try(t, false) {
		t.Fatal("a mode change is changed once")
	}
	if fi, _ := os.Stat(filepath.Join(dir, "out.tar")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 0600", fi.Mode())
	}
	if negtest.Snapshot(t, filepath.Join(dir, "app")) != before {
		t.Fatal("the paths changed")
	}
}

func TestRemoveSources(t *testing.T) {
	task.Out = io.Discard
	for _, format := range []string{"tgz", "zip"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			tree(t, dir)
			dest := filepath.Join(dir, "out."+format)
			setInputs(t, dir, "PATHS", "{dir}/app\n{dir}/other.txt", "DEST", dest, "REMOVESOURCES", "true")
			if !try(t, true) {
				t.Fatal("checkOnly: changed false")
			}
			if _, err := os.Stat(filepath.Join(dir, "app")); err != nil {
				t.Fatal("checkOnly removed the paths")
			}
			want := names(t, mustArchive(t, dir, format), format)
			if !try(t, false) {
				t.Fatal("first run: changed false")
			}
			for _, p := range []string{"app", "other.txt"} {
				if _, err := os.Lstat(filepath.Join(dir, p)); err == nil {
					t.Errorf("%s not removed", p)
				}
			}
			if got := names(t, dest, format); !slices.Equal(got, want) {
				t.Errorf("entries %q, want %q", got, want)
			}
			if try(t, false) || try(t, true) {
				t.Fatal("second run: changed true")
			}
		})
	}
}

// mustArchive writes an archive of dir/app and dir/other.txt elsewhere, to know what removeSources must keep.
func mustArchive(t *testing.T, dir, format string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ref."+format)
	in := inputs{paths: []string{filepath.Join(dir, "app"), filepath.Join(dir, "other.txt")}, dest: p, format: format, mode: 0o644}
	es, srcs, err := collect(in)
	if err != nil {
		t.Fatal(err)
	}
	if err := write(in, es, srcs); err != nil {
		t.Fatal(err)
	}
	return p
}

// An archive already in place and equal is kept, and only then are the paths removed.
func TestRemoveSourcesArchiveInPlace(t *testing.T) {
	task.Out = io.Discard
	dir := t.TempDir()
	tree(t, dir)
	setInputs(t, dir, "PATHS", "{dir}/app", "DEST", "{dir}/out.tgz")
	try(t, false)
	fi, _ := os.Stat(filepath.Join(dir, "out.tgz"))
	t.Setenv("INPUT_REMOVESOURCES", "true")
	if !try(t, false) {
		t.Fatal("changed false")
	}
	if _, err := os.Stat(filepath.Join(dir, "app")); err == nil {
		t.Fatal("app not removed")
	}
	if fi2, _ := os.Stat(filepath.Join(dir, "out.tgz")); !os.SameFile(fi, fi2) {
		t.Fatal("the equal archive was written again")
	}
}

// A source folder given as a link is stored as that link, not followed.
func TestSourceIsLink(t *testing.T) {
	task.Out = io.Discard
	dir := t.TempDir()
	tree(t, dir)
	if err := os.Symlink(filepath.Join(dir, "app"), filepath.Join(dir, "current")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	setInputs(t, dir, "PATHS", "{dir}/current", "DEST", "{dir}/out.tar")
	try(t, false)
	es, _ := readArchive(filepath.Join(dir, "out.tar"), "tar")
	if len(es) != 1 || es[0].mode.Type() != fs.ModeSymlink {
		t.Fatalf("entries %+v, want the link alone", es)
	}
}

// Exclude patterns are matched as text, so shell syntax in one is just a name.
func TestExcludeLiteral(t *testing.T) {
	task.Out = io.Discard
	dir := t.TempDir()
	tree(t, dir)
	odd := "x;echo INJECTED"
	if err := os.WriteFile(filepath.Join(dir, "app", odd), nil, 0o644); err != nil {
		t.Skip("this OS refuses the name:", err)
	}
	setInputs(t, dir, "PATHS", "{dir}/app", "DEST", "{dir}/out.zip", "EXCLUDE", odd+"\nsub/*.log")
	try(t, false)
	got := names(t, filepath.Join(dir, "out.zip"), "zip")
	if slices.Contains(got, "app/"+odd) || slices.Contains(got, "app/sub/c.log") || !slices.Contains(got, "app/sub/b.txt") {
		t.Fatalf("entries %q", got)
	}
}

// A dest reached through a link into a source is refused, as a plain one is.
func TestDestThroughLink(t *testing.T) {
	task.Out = io.Discard
	dir := t.TempDir()
	tree(t, dir)
	if err := os.Symlink(filepath.Join(dir, "app", "sub"), filepath.Join(dir, "into")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	setInputs(t, dir, "PATHS", "{dir}/app", "DEST", "{dir}/into/out.tgz")
	before := negtest.Snapshot(t, dir)
	if err := run(&task.Run{}); err == nil || !strings.Contains(err.Error(), "inside the path") {
		t.Fatalf("error %v", err)
	}
	if negtest.Snapshot(t, dir) != before {
		t.Fatal("something changed")
	}
}
