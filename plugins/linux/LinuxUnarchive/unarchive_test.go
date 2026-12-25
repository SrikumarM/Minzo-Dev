// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/linux/internal/negtest"
)

var old = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

// ent is one member of a test archive: typ f, d, l (link) or h (hard link).
type ent struct {
	name string
	typ  byte
	body string // the content, or the link target
	mode int64
}

var sample = []ent{
	{"app/", 'd', "", 0o755}, {"app/a.txt", 'f', "alpha\n", 0o644}, {"app/bin/run", 'f', "#!/bin/sh\n", 0o755},
	{"app/logs/x.log", 'f', "log\n", 0o644}, {"app/cur", 'l', "a.txt", 0o777},
}

// mkArchive writes ents as a tar, tgz or zip at p.
func mkArchive(t *testing.T, p, kind string, ents []ent) {
	t.Helper()
	var buf bytes.Buffer
	if kind == "zip" {
		zw := zip.NewWriter(&buf)
		for _, e := range ents {
			h := &zip.FileHeader{Name: e.name, Modified: old, Method: zip.Deflate}
			m := fs.FileMode(e.mode)
			switch e.typ {
			case 'd':
				m |= fs.ModeDir
			case 'l':
				m |= fs.ModeSymlink
			}
			h.SetMode(m)
			w, err := zw.CreateHeader(h)
			if err != nil {
				t.Fatal(err)
			}
			if e.typ != 'd' {
				io.WriteString(w, e.body)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
	} else {
		var w io.Writer = &buf
		var gz *gzip.Writer
		if kind == "tgz" {
			gz = gzip.NewWriter(&buf)
			w = gz
		}
		tw := tar.NewWriter(w)
		for _, e := range ents {
			h := &tar.Header{Name: e.name, Mode: e.mode, ModTime: old, Format: tar.FormatPAX}
			switch e.typ {
			case 'd':
				h.Typeflag = tar.TypeDir
			case 'l':
				h.Typeflag, h.Linkname = tar.TypeSymlink, e.body
			case 'h':
				h.Typeflag, h.Linkname = tar.TypeLink, e.body
			default:
				h.Typeflag, h.Size = tar.TypeReg, int64(len(e.body))
			}
			if err := tw.WriteHeader(h); err != nil {
				t.Fatal(err)
			}
			if h.Typeflag == tar.TypeReg {
				io.WriteString(tw, e.body)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if gz != nil {
			gz.Close()
		}
	}
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func setInputs(t *testing.T, kv ...string) {
	t.Helper()
	for i := 0; i+1 < len(kv); i += 2 {
		t.Setenv("INPUT_"+kv[i], kv[i+1])
	}
}

// try runs the task and returns changed, its outputs and its error.
func try(t *testing.T, checkOnly bool) (bool, map[string]string, error) {
	t.Helper()
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	outs := map[string]string{}
	un := strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[k] = un.Replace(v)
		}
	}
	return r.Changed, outs, err
}

func mustRun(t *testing.T, checkOnly bool) (bool, map[string]string) {
	t.Helper()
	changed, outs, err := try(t, checkOnly)
	if err != nil {
		t.Fatal(err)
	}
	return changed, outs
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFormats(t *testing.T) {
	for _, kind := range []string{"tar", "tgz", "zip"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			src, dest := filepath.Join(dir, "a."+kind), filepath.Join(dir, "out")
			os.Mkdir(dest, 0o755)
			mkArchive(t, src, kind, sample)
			setInputs(t, "SRC", src, "DEST", dest, "LISTFILES", "true")
			changed, outs := mustRun(t, false)
			if !changed || outs["extractedCount"] != "5" || outs["dest"] != dest {
				t.Fatalf("first run: changed %v, outputs %v", changed, outs)
			}
			if got := outs["files"]; got != `["app/","app/a.txt","app/bin/run","app/logs/x.log","app/cur"]` {
				t.Errorf("files %s", got)
			}
			if read(t, filepath.Join(dest, "app/a.txt")) != "alpha\n" || read(t, filepath.Join(dest, "app/cur")) != "alpha\n" {
				t.Error("wrong content")
			}
			if l, _ := os.Readlink(filepath.Join(dest, "app/cur")); l != "a.txt" {
				t.Errorf("link %q", l)
			}
			if fi, _ := os.Stat(filepath.Join(dest, "app/a.txt")); !fi.ModTime().Equal(old) {
				t.Errorf("mtime %v, want %v", fi.ModTime(), old)
			}
			if runtime.GOOS == "linux" {
				if fi, _ := os.Stat(filepath.Join(dest, "app/bin/run")); fi.Mode().Perm()&0o100 == 0 {
					t.Errorf("mode %v lost the x bit", fi.Mode())
				}
			}
			if changed, outs := mustRun(t, false); changed || outs["extractedCount"] != "0" {
				t.Fatalf("second run: changed %v, outputs %v", changed, outs)
			}
		})
	}
}

// The bzip2 and xz fixtures were made with GNU tar, bzip2 and xz, as the standard library writes neither.
func TestFixtures(t *testing.T) {
	for _, name := range []string{"sample.tar.bz2", "sample.tar.xz"} {
		t.Run(name, func(t *testing.T) {
			dest := t.TempDir()
			src, _ := filepath.Abs(filepath.Join("testdata", name))
			setInputs(t, "SRC", src, "DEST", dest)
			_, _, err := try(t, false)
			if _, lerr := exec.LookPath("xz"); strings.HasSuffix(name, ".xz") && lerr != nil {
				if err == nil || !strings.Contains(err.Error(), "needs the xz program") {
					t.Fatalf("without xz: error %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if read(t, filepath.Join(dest, "app/sub/b.txt")) != "beta\n" {
				t.Fatal("wrong content")
			}
			if changed, _ := mustRun(t, false); changed {
				t.Fatal("second run changed")
			}
		})
	}
}

func setup(t *testing.T, ents []ent) (dir, dest string) {
	t.Helper()
	dir = t.TempDir()
	dest = filepath.Join(dir, "out")
	os.Mkdir(dest, 0o755)
	mkArchive(t, filepath.Join(dir, "a.tgz"), "tgz", ents)
	setInputs(t, "SRC", filepath.Join(dir, "a.tgz"), "DEST", dest)
	return dir, dest
}

func TestCheckOnly(t *testing.T) {
	dir, _ := setup(t, sample)
	before := negtest.Snapshot(t, dir)
	if changed, outs := mustRun(t, true); !changed || outs["extractedCount"] != "5" {
		t.Fatalf("checkOnly: changed %v, outputs %v", changed, outs)
	}
	if negtest.Snapshot(t, dir) != before {
		t.Fatal("checkOnly changed the folder")
	}
	mustRun(t, false)
	if changed, _ := mustRun(t, true); changed {
		t.Fatal("checkOnly after the extraction says changed")
	}
}

func TestCompare(t *testing.T) {
	_, dest := setup(t, sample)
	mustRun(t, false)
	a := filepath.Join(dest, "app/a.txt")
	now := time.Now()
	os.Chtimes(a, now, now) // same content, other time: left as it is
	if changed, _ := mustRun(t, false); changed {
		t.Fatal("a time-only difference was written")
	}
	os.WriteFile(a, []byte("ALPHA\n"), 0o644) // same size, other content
	if changed, outs := mustRun(t, false); !changed || outs["extractedCount"] != "1" || read(t, a) != "alpha\n" {
		t.Fatalf("changed %v outputs %v content %q", changed, outs, read(t, a))
	}
	os.WriteFile(a, []byte("longer content\n"), 0o644)
	if changed, _ := mustRun(t, false); !changed || read(t, a) != "alpha\n" {
		t.Fatal("other size not written")
	}
}

func TestKeepNewer(t *testing.T) {
	_, dest := setup(t, sample)
	mustRun(t, false)
	a := filepath.Join(dest, "app/a.txt")
	os.WriteFile(a, []byte("mine\n"), 0o644) // now newer than the archive's copy
	setInputs(t, "KEEPNEWER", "true")
	if changed, _ := mustRun(t, false); changed || read(t, a) != "mine\n" {
		t.Fatal("keepNewer replaced a newer file")
	}
	os.Chtimes(a, old.Add(-time.Hour), old.Add(-time.Hour))
	if changed, _ := mustRun(t, false); !changed || read(t, a) != "alpha\n" {
		t.Fatal("keepNewer kept an older file")
	}
}

func TestIncludeExclude(t *testing.T) {
	for _, c := range []struct {
		in, pat string
		want    []string
	}{
		{"EXCLUDE", "*.log", []string{"app", "app/a.txt", "app/bin", "app/bin/run", "app/cur"}},
		{"EXCLUDE", "app/bin\napp/logs/", []string{"app", "app/a.txt", "app/cur"}},
		{"INCLUDE", "app/bin", []string{"app", "app/bin", "app/bin/run"}},
		{"INCLUDE", "*.txt", []string{"app", "app/a.txt"}},
	} {
		t.Run(c.in+" "+c.pat, func(t *testing.T) {
			_, dest := setup(t, sample)
			setInputs(t, c.in, c.pat)
			mustRun(t, false)
			var got []string
			filepath.WalkDir(dest, func(p string, d fs.DirEntry, err error) error {
				if rel, _ := filepath.Rel(dest, p); rel != "." {
					got = append(got, filepath.ToSlash(rel))
				}
				return nil
			})
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Fatalf("extracted %v, want %v", got, c.want)
			}
			if changed, _ := mustRun(t, false); changed {
				t.Fatal("second run changed")
			}
		})
	}
}

func TestCreates(t *testing.T) {
	dir, dest := setup(t, sample)
	marker := filepath.Join(dir, "done")
	os.WriteFile(marker, nil, 0o644)
	setInputs(t, "CREATES", marker)
	if changed, outs := mustRun(t, false); changed || outs["extractedCount"] != "0" {
		t.Fatal("creates did not skip")
	}
	if _, err := os.Lstat(filepath.Join(dest, "app")); err == nil {
		t.Fatal("extracted although creates exists")
	}
	setInputs(t, "CREATES", filepath.Join(dir, "missing"))
	if changed, _ := mustRun(t, false); !changed {
		t.Fatal("creates missing, nothing extracted")
	}
}

func TestDuplicates(t *testing.T) {
	_, dest := setup(t, []ent{{"f", 'f', "first\n", 0o644}, {"f", 'f', "second!\n", 0o644}})
	mustRun(t, false)
	if read(t, filepath.Join(dest, "f")) != "second!\n" {
		t.Fatal("the last entry did not win")
	}
	if changed, _ := mustRun(t, false); changed {
		t.Fatal("second run changed")
	}
}

func TestHardLink(t *testing.T) {
	_, dest := setup(t, []ent{{"a", 'f', "x\n", 0o644}, {"b", 'h', "a", 0}})
	mustRun(t, false)
	fa, _ := os.Stat(filepath.Join(dest, "a"))
	fb, err := os.Stat(filepath.Join(dest, "b"))
	if err != nil || !os.SameFile(fa, fb) {
		t.Fatal("b is not a hard link of a")
	}
	if changed, _ := mustRun(t, false); changed {
		t.Fatal("second run changed")
	}
}

// When the target of a hard link is written again, the link is made again too, so the next run is clean.
func TestHardLinkTargetChanged(t *testing.T) {
	_, dest := setup(t, []ent{{"a", 'f', "x\n", 0o644}, {"b", 'h', "a", 0}})
	mustRun(t, false)
	a := filepath.Join(dest, "a")
	os.Remove(a)
	os.WriteFile(a, []byte("other\n"), 0o644)
	if changed, outs := mustRun(t, false); !changed || outs["extractedCount"] != "2" {
		t.Fatalf("changed %v outputs %v", changed, outs)
	}
	fa, _ := os.Stat(a)
	fb, _ := os.Stat(filepath.Join(dest, "b"))
	if !os.SameFile(fa, fb) || read(t, a) != "x\n" {
		t.Fatal("b is not a hard link of the new a")
	}
	if changed, _ := mustRun(t, false); changed {
		t.Fatal("third run changed")
	}
}

// A folder listed after a file inside it is no error.
func TestFolderAfterItsFile(t *testing.T) {
	_, dest := setup(t, []ent{{"d/f", 'f', "x", 0o644}, {"d/", 'd', "", 0o755}})
	if changed, _ := mustRun(t, false); !changed || read(t, filepath.Join(dest, "d/f")) != "x" {
		t.Fatal("not extracted")
	}
	if changed, _ := mustRun(t, false); changed {
		t.Fatal("second run changed")
	}
}

// A link at the path of a file is replaced, never written through.
func TestLinkReplaced(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need rights on Windows")
	}
	dir, dest := setup(t, []ent{{"f", 'f', "new\n", 0o644}})
	outside := filepath.Join(dir, "outside")
	os.WriteFile(outside, []byte("keep\n"), 0o644)
	os.Symlink(outside, filepath.Join(dest, "f"))
	mustRun(t, false)
	if read(t, outside) != "keep\n" {
		t.Fatal("the file outside was written through the link")
	}
	if fi, _ := os.Lstat(filepath.Join(dest, "f")); !fi.Mode().IsRegular() {
		t.Fatal("f is still a link")
	}
}

func TestWrongKind(t *testing.T) {
	_, dest := setup(t, []ent{{"f", 'f', "x", 0o644}})
	os.Mkdir(filepath.Join(dest, "f"), 0o755)
	if _, _, err := try(t, false); err == nil || !strings.Contains(err.Error(), "is a folder in dest") {
		t.Fatalf("error %v", err)
	}
	_, dest = setup(t, []ent{{"d/", 'd', "", 0o755}})
	os.WriteFile(filepath.Join(dest, "d"), nil, 0o644)
	if _, _, err := try(t, false); err == nil || !strings.Contains(err.Error(), "not a folder in dest") {
		t.Fatalf("error %v", err)
	}
}

func TestMode(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("modes are Linux")
	}
	_, dest := setup(t, sample)
	setInputs(t, "MODE", "u=rwX,g=rX,o=")
	mustRun(t, false)
	for p, want := range map[string]fs.FileMode{"app": 0o750, "app/a.txt": 0o640, "app/bin/run": 0o750} {
		if fi, _ := os.Lstat(filepath.Join(dest, p)); fi.Mode().Perm() != want {
			t.Errorf("%s mode %v, want %v", p, fi.Mode().Perm(), want)
		}
	}
	if changed, _ := mustRun(t, false); changed {
		t.Fatal("second run changed")
	}
	os.Chmod(filepath.Join(dest, "app/a.txt"), 0o666)
	if changed, outs := mustRun(t, false); !changed || outs["extractedCount"] != "0" {
		t.Fatal("a mode difference alone was not set, or counted as an extraction")
	}
	setInputs(t, "MODE", "0600")
	mustRun(t, false)
	if fi, _ := os.Lstat(filepath.Join(dest, "app")); fi.Mode().Perm() != 0o600 {
		t.Errorf("folder mode %v", fi.Mode().Perm())
	}
	os.Chmod(filepath.Join(dest, "app"), 0o755) // so the test's clean-up can remove it without root
}

func TestOwner(t *testing.T) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		t.Skip("needs root on Linux")
	}
	_, dest := setup(t, sample)
	setInputs(t, "OWNER", "4321", "GROUP", "4322")
	mustRun(t, false)
	fi, _ := os.Lstat(filepath.Join(dest, "app/bin/run"))
	if uid, gid, _ := textfile.Owner(fi); uid != 4321 || gid != 4322 {
		t.Fatalf("owner %d:%d", uid, gid)
	}
	if fi.Mode().Perm()&0o100 == 0 {
		t.Fatal("chown lost the mode")
	}
	if changed, _ := mustRun(t, false); changed {
		t.Fatal("second run changed")
	}
}

func TestMissingTool(t *testing.T) {
	dir, dest := setup(t, sample)
	src := filepath.Join(dir, "a.tar.xz")
	os.WriteFile(src, []byte{0xfd, '7', 'z', 'X', 'Z', 0, 1, 2}, 0o644)
	setInputs(t, "SRC", src)
	defer func(f func(string) (string, error)) { lookPath = f }(lookPath)
	lookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	before := negtest.Snapshot(t, dest)
	if changed, _, err := try(t, false); err == nil || !strings.Contains(err.Error(), "needs the xz program") || changed {
		t.Fatalf("error %v changed %v", err, changed)
	}
	if negtest.Snapshot(t, dest) != before {
		t.Fatal("dest changed")
	}
}

func TestNotAnArchive(t *testing.T) {
	dir, _ := setup(t, sample)
	os.WriteFile(filepath.Join(dir, "a.tgz"), []byte("hello, not an archive"), 0o644)
	if _, _, err := try(t, false); err == nil || !strings.Contains(err.Error(), "is not a zip, tar") {
		t.Fatalf("error %v", err)
	}
}

func TestURL(t *testing.T) {
	dir, dest := setup(t, sample)
	data, _ := os.ReadFile(filepath.Join(dir, "a.tgz"))
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(data) }))
	defer srv.Close()
	t.Setenv("MZ_TEMP", t.TempDir())
	setInputs(t, "SRC", srv.URL+"/get?x=1", "REMOTESRC", "true")
	if _, _, err := try(t, false); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("an untrusted certificate was accepted: %v", err)
	}
	setInputs(t, "VALIDATECERTS", "false")
	if changed, _ := mustRun(t, false); !changed || read(t, filepath.Join(dest, "app/a.txt")) != "alpha\n" {
		t.Fatal("not extracted from the URL")
	}
	if changed, _ := mustRun(t, false); changed {
		t.Fatal("second run changed")
	}
	if files, _ := os.ReadDir(os.Getenv("MZ_TEMP")); len(files) != 0 {
		t.Fatalf("the download was left in MZ_TEMP: %v", files)
	}
}

// Archives that try to write outside dest fail before anything is written, also when the bad entry
// comes after good ones.
func TestEscapes(t *testing.T) {
	good := ent{"ok.txt", 'f', "fine\n", 0o644}
	cases := []struct {
		name string
		ents []ent
		kind string
		want string
	}{
		{"dot dot", []ent{good, {"../evil", 'f', "x", 0o644}}, "tgz", "outside dest"},
		{"deep dot dot", []ent{good, {"a/../../evil", 'f', "x", 0o644}}, "tar", "outside dest"},
		{"absolute", []ent{good, {"/tmp/evil", 'f', "x", 0o644}}, "tgz", "absolute"},
		{"zip dot dot", []ent{good, {"../evil", 'f', "x", 0o644}}, "zip", "outside dest"},
		{"zip absolute", []ent{good, {"/evil", 'f', "x", 0o644}}, "zip", "absolute"},
		{"link out", []ent{good, {"l", 'l', "../outside", 0o777}}, "tgz", "outside dest"},
		{"link absolute", []ent{good, {"l", 'l', "/etc", 0o777}}, "tgz", "outside dest"},
		{"link deep out", []ent{good, {"a/b/l", 'l', "../../../x", 0o777}}, "tar", "outside dest"},
		{"zip link out", []ent{good, {"l", 'l', "../../x", 0o777}}, "zip", "outside dest"},
		{"link then write through", []ent{good, {"l", 'l', "/tmp", 0o777}, {"l/evil", 'f', "x", 0o644}}, "tgz", "outside dest"},
		{"hard link out", []ent{good, {"h", 'h', "../outside", 0}}, "tgz", "outside dest"},
		{"hard link absolute", []ent{good, {"h", 'h', "/etc/passwd", 0}}, "tgz", "absolute"},
		// Each target looks inside dest when .. is folded by name, but on disk a link part takes it elsewhere.
		{"target through a link", []ent{good, {"a/up", 'l', "..", 0o777}, {"l", 'l', "a/up/../outside", 0o777}}, "tar", "outside dest"},
		{"link in a link", []ent{good, {"d", 'l', ".", 0o777}, {"d/l", 'l', "../outside", 0o777}}, "tar", "outside dest"},
		{"zip link in a link", []ent{good, {"d", 'l', ".", 0o777}, {"d/l", 'l', "../outside", 0o777}}, "zip", "outside dest"},
		{"hard link to a link", []ent{good, {"sub/a", 'l', "../outside", 0o777}, {"h", 'h', "sub/a", 0}}, "tar", "outside dest"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			dest := filepath.Join(dir, "x", "out")
			os.MkdirAll(dest, 0o755)
			os.WriteFile(filepath.Join(dir, "x", "outside"), []byte("keep"), 0o644)
			src := filepath.Join(dir, "a.arc")
			mkArchive(t, src, c.kind, c.ents)
			setInputs(t, "SRC", src, "DEST", dest)
			before := negtest.Snapshot(t, dir)
			for _, checkOnly := range []bool{true, false} {
				changed, _, err := try(t, checkOnly)
				if err == nil || !strings.Contains(err.Error(), c.want) || changed {
					t.Fatalf("checkOnly %v: error %v, changed %v; want an error with %q", checkOnly, err, changed, c.want)
				}
			}
			if negtest.Snapshot(t, dir) != before {
				t.Fatal("something was written")
			}
		})
	}
}

// A link already in dest that points outside cannot carry a write out.
func TestExistingLinkOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need rights on Windows")
	}
	dir, dest := setup(t, []ent{{"ok", 'f', "x", 0o644}, {"a/evil", 'f', "x", 0o644}})
	outside := filepath.Join(dir, "outside")
	os.Mkdir(outside, 0o755)
	os.Symlink(outside, filepath.Join(dest, "a"))
	before := negtest.Snapshot(t, dir)
	changed, _, err := try(t, false)
	if err == nil || !strings.Contains(err.Error(), "cannot be written inside dest") || changed {
		t.Fatalf("error %v changed %v", err, changed)
	}
	if negtest.Snapshot(t, dir) != before {
		t.Fatal("something was written")
	}
}

// A link already in dest that points back into it cannot carry a new link's target out either.
func TestExistingLinkIn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need rights on Windows")
	}
	dir, dest := setup(t, []ent{{"ok", 'f', "x", 0o644}, {"d/l", 'l', "../outside", 0o777}})
	os.Symlink(".", filepath.Join(dest, "d"))
	before := negtest.Snapshot(t, dir)
	changed, _, err := try(t, false)
	if err == nil || !strings.Contains(err.Error(), "outside dest") || changed {
		t.Fatalf("error %v changed %v", err, changed)
	}
	if negtest.Snapshot(t, dir) != before {
		t.Fatal("something was written")
	}
	// A link that climbs before it names folders, and only as far as its own folder allows, is fine.
	_, dest = setup(t, []ent{{"a/b/l", 'l', "../../c/./d", 0o777}, {"a/x", 'l', "b/l", 0o777}})
	if _, _, err := try(t, false); err != nil {
		t.Fatal(err)
	}
	if l, _ := os.Readlink(filepath.Join(dest, "a/b/l")); l != "../../c/./d" {
		t.Errorf("link %q", l)
	}
}

func TestDeviceLeftOut(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "out")
	os.Mkdir(dest, 0o755)
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	tw.WriteHeader(&tar.Header{Name: "fifo", Typeflag: tar.TypeFifo, Mode: 0o644, ModTime: old})
	tw.WriteHeader(&tar.Header{Name: "f", Typeflag: tar.TypeReg, Mode: 0o644, Size: 1, ModTime: old})
	tw.Write([]byte("x"))
	tw.Close()
	os.WriteFile(filepath.Join(dir, "a.tar"), buf.Bytes(), 0o644)
	setInputs(t, "SRC", filepath.Join(dir, "a.tar"), "DEST", dest)
	if _, outs := mustRun(t, false); outs["extractedCount"] != "1" {
		t.Fatalf("outputs %v", outs)
	}
	if _, err := os.Lstat(filepath.Join(dest, "fifo")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the FIFO was made")
	}
}

// The working folder is where a relative src starts.
func TestRelativeSrc(t *testing.T) {
	dir, dest := setup(t, sample)
	t.Chdir(dir)
	setInputs(t, "SRC", "a.tgz")
	if changed, _ := mustRun(t, false); !changed || read(t, filepath.Join(dest, "app/a.txt")) != "alpha\n" {
		t.Fatal("relative src not extracted")
	}
}
