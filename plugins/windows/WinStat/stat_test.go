// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

// fake is a read-only file system of the paths in lstat; it records every call, by name and path.
type fake struct {
	lstat    map[string]entry
	stat     map[string]entry // what Stat gives through a link; a path missing here is a link to nothing
	links    map[string]string
	data     map[string]string
	lstatErr error
	linkErr  error
	owner    string
	ownerErr error
	version  [2]string
	verErr   error
	openErr  error
	readErr  error
	calls    []string
}

func (f *fake) rec(op, p string) { f.calls = append(f.calls, op+" "+p) }

func (f *fake) Lstat(p string) (entry, error) {
	f.rec("lstat", p)
	if f.lstatErr != nil {
		return entry{}, f.lstatErr
	}
	e, ok := f.lstat[p]
	if !ok {
		return entry{}, &fs.PathError{Op: "lstat", Path: p, Err: fs.ErrNotExist}
	}
	return e, nil
}

func (f *fake) Stat(p string) (entry, error) {
	f.rec("stat", p)
	if e, ok := f.stat[p]; ok {
		return e, nil
	}
	if e, ok := f.lstat[p]; ok && e.Mode&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
		return e, nil
	}
	return entry{}, &fs.PathError{Op: "stat", Path: p, Err: fs.ErrNotExist}
}

func (f *fake) Readlink(p string) (string, error) {
	f.rec("readlink", p)
	if t, ok := f.links[p]; ok && f.linkErr == nil {
		return t, nil
	}
	return "", errors.New("not a link")
}

type reader struct {
	io.Reader
	err error
}

func (r reader) Read(b []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	return r.Reader.Read(b)
}

func (f *fake) Open(p string) (io.ReadCloser, error) {
	f.rec("open", p)
	if f.openErr != nil {
		return nil, f.openErr
	}
	return io.NopCloser(reader{strings.NewReader(f.data[p]), f.readErr}), nil
}

func (f *fake) Owner(p string) (string, error) {
	f.rec("owner", p)
	return f.owner, f.ownerErr
}

func (f *fake) Version(p string) (string, string, error) {
	f.rec("version", p)
	return f.version[0], f.version[1], f.verErr
}

func (f *fake) called(op string) bool {
	for _, c := range f.calls {
		if strings.HasPrefix(c, op+" ") {
			return true
		}
	}
	return false
}

// root is an absolute folder on this OS; the fake never touches it.
var root = filepath.VolumeName(os.TempDir()) + string(os.PathSeparator) + "mz-stat"

func at(name string) string { return filepath.Join(root, name) }

var (
	when    = time.Date(2026, 12, 24, 15, 4, 5, 0, time.FixedZone("IST", 5*3600+1800))
	made    = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	aFile   = entry{Mode: 0o666, Size: 5, ModTime: when, Created: made, Attrs: 0x20}
	aDir    = entry{Mode: fs.ModeDir | 0o777, ModTime: when, Created: made, Attrs: 0x10}
	symlink = entry{Mode: fs.ModeSymlink | 0o666, ModTime: when, Created: made, Attrs: 0x420}
	junct   = entry{Mode: fs.ModeIrregular | 0o666, ModTime: when, Created: made, Attrs: 0x410}
)

func newFake() *fake {
	return &fake{
		lstat: map[string]entry{at("hello.txt"): aFile, at("app.exe"): aFile, at("dir"): aDir, at("link"): symlink,
			at("tool.EXE"): symlink, at("dirlink"): symlink, at("dangling"): symlink, at("junction"): junct,
			at("cloud.txt"): {Mode: fs.ModeIrregular | 0o666, Size: 5, ModTime: when, Attrs: 0x400420}},
		stat: map[string]entry{at("link"): aFile, at("tool.EXE"): aFile, at("dirlink"): aDir, at("junction"): aDir,
			at("cloud.txt"): aFile},
		links: map[string]string{at("link"): at("hello.txt"), at("tool.EXE"): at("app.exe"), at("dirlink"): at("dir"),
			at("dangling"): at("gone"), at("junction"): at("dir")},
		data:    map[string]string{at("hello.txt"): "hello", at("link"): "hello", at("app.exe"): "hello", at("tool.EXE"): "hello", at("cloud.txt"): "hello"},
		owner:   `BUILTIN\Administrators`,
		version: [2]string{"10.0.26100.1", "10.0.26100.2"},
	}
}

// runWith runs the task on f with the inputs set, and returns the error, the outputs set and the log.
func runWith(t *testing.T, f *fake, inputs map[string]string) (error, map[string]string, string) {
	t.Helper()
	for _, k := range []string{"path", "checksum", "maxSize", "failIfMissing", "checkOnly"} {
		t.Setenv("INPUT_"+task.EnvName(k), inputs[k])
	}
	var buf bytes.Buffer
	task.Out = &buf
	t.Cleanup(func() { task.Out = os.Stdout })
	r := &task.Run{CheckOnly: inputs["checkOnly"] == "true"}
	err := run(r, f)
	if r.Changed {
		t.Errorf("the run counts as changed")
	}
	out := map[string]string{}
	for _, line := range strings.Split(buf.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			name, value, _ := strings.Cut(rest, ";isOutput=true]")
			out[name] = value
		}
	}
	return err, out, buf.String()
}

func want(t *testing.T, out map[string]string, w map[string]string) {
	t.Helper()
	for _, o := range (facts{}).outputs() {
		if _, ok := out[o[0]]; !ok {
			t.Errorf("output %s not set", o[0])
		}
		if out[o[0]] != w[o[0]] {
			t.Errorf("%s = %q, want %q", o[0], out[o[0]], w[o[0]])
		}
	}
}

func TestFile(t *testing.T) {
	for algo, sum := range map[string]string{
		"sha256": "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824",
		"SHA1":   "aaf4c61ddcc5e8a2dabede0f3b482cd9aea9434d",
		"md5":    "5d41402abc4b2a76b9719d911017c592",
		"none":   "",
		"":       "",
	} {
		for _, checkOnly := range []string{"false", "true"} {
			f := newFake()
			err, out, _ := runWith(t, f, map[string]string{"path": at("hello.txt"), "checksum": algo, "checkOnly": checkOnly})
			if err != nil {
				t.Fatalf("%s: %v", algo, err)
			}
			want(t, out, map[string]string{"exists": "true", "type": "file", "size": "5", "lastWriteTime": "2026-12-24T09:34:05Z",
				"creationTime": "2026-01-02T03:04:05Z", "attributes": "Archive", "owner": `BUILTIN\Administrators`, "checksum": sum})
			if f.called("version") || f.called("readlink") {
				t.Errorf("%s: calls %q; a .txt file has no version and is no link", algo, f.calls)
			}
			if f.called("open") != (sum != "") {
				t.Errorf("%s: calls %q", algo, f.calls)
			}
		}
	}
}

func TestExecutableVersion(t *testing.T) {
	f := newFake()
	err, out, _ := runWith(t, f, map[string]string{"path": at("app.exe")})
	if err != nil {
		t.Fatal(err)
	}
	if out["fileVersion"] != "10.0.26100.1" || out["productVersion"] != "10.0.26100.2" {
		t.Errorf("versions %q %q", out["fileVersion"], out["productVersion"])
	}

	f = newFake()
	f.verErr = errors.New("access denied")
	err, out, log := runWith(t, f, map[string]string{"path": at("app.exe")})
	if err != nil || out["fileVersion"] != "" || out["productVersion"] != "" || !strings.Contains(log, "type=warning]read the version") {
		t.Errorf("a version error: %v %q %q\n%s", err, out["fileVersion"], out["productVersion"], log)
	}
	f = newFake()
	f.lstat[at("app.exe")] = entry{Mode: 0o666, Size: 5, ModTime: when, Attrs: 0x400020}
	err, out, log = runWith(t, f, map[string]string{"path": at("app.exe"), "checksum": "md5"})
	if err != nil || f.called("version") || out["fileVersion"] != "" || out["checksum"] == "" || !strings.Contains(log, "only in the cloud") {
		t.Errorf("a cloud-only placeholder: %v %q, calls %q", err, out, f.calls)
	}
	f = newFake()
	f.version = [2]string{}
	if err, out, _ := runWith(t, f, map[string]string{"path": at("app.exe")}); err != nil || out["fileVersion"] != "" {
		t.Errorf("no version resource: %v %q", err, out["fileVersion"])
	}
}

func TestDirectory(t *testing.T) {
	f := newFake()
	err, out, log := runWith(t, f, map[string]string{"path": at("dir"), "checksum": "sha256"})
	if err != nil {
		t.Fatal(err)
	}
	want(t, out, map[string]string{"exists": "true", "type": "directory", "lastWriteTime": "2026-12-24T09:34:05Z",
		"creationTime": "2026-01-02T03:04:05Z", "attributes": "Directory", "owner": `BUILTIN\Administrators`})
	if f.called("open") || f.called("version") || !strings.Contains(log, "No checksum") {
		t.Errorf("calls %q\n%s", f.calls, log)
	}
}

func TestRoot(t *testing.T) {
	r := filepath.VolumeName(os.TempDir()) + string(os.PathSeparator)
	f := newFake()
	f.lstat[r] = aDir
	if err, out, _ := runWith(t, f, map[string]string{"path": r}); err != nil || out["type"] != "directory" {
		t.Errorf("the drive root: %v %q", err, out["type"])
	}
}

func TestLinks(t *testing.T) {
	cases := []struct {
		path, typ, target, sum, ver string
	}{
		{"link", "link", at("hello.txt"), "5d41402abc4b2a76b9719d911017c592", ""},
		{"tool.EXE", "link", at("app.exe"), "5d41402abc4b2a76b9719d911017c592", "10.0.26100.1"},
		{"dirlink", "link", at("dir"), "", ""},
		{"dangling", "link", at("gone"), "", ""},
		{"junction", "link", at("dir"), "", ""},
		{"cloud.txt", "file", "", "5d41402abc4b2a76b9719d911017c592", ""}, // a reparse point that is no link
	}
	for _, c := range cases {
		f := newFake()
		err, out, _ := runWith(t, f, map[string]string{"path": at(c.path), "checksum": "md5"})
		if err != nil {
			t.Fatalf("%s: %v", c.path, err)
		}
		if out["type"] != c.typ || out["linkTarget"] != c.target || out["checksum"] != c.sum || out["fileVersion"] != c.ver {
			t.Errorf("%s: %q", c.path, out)
		}
		if c.typ == "link" && out["size"] != "" {
			t.Errorf("%s: a link has no size, got %q", c.path, out["size"])
		}
	}
	f := newFake()
	if _, out, _ := runWith(t, f, map[string]string{"path": at("junction")}); out["attributes"] != "Directory,ReparsePoint" {
		t.Errorf("junction attributes %q", out["attributes"])
	}

	// A symlink whose target cannot be read is still a link; a junction-like reparse point that is no link is a folder.
	f = newFake()
	f.linkErr = errors.New("access denied")
	err, out, log := runWith(t, f, map[string]string{"path": at("link")})
	if err != nil || out["type"] != "link" || out["linkTarget"] != "" || !strings.Contains(log, "type=warning]read the target") {
		t.Errorf("unreadable link: %v %q\n%s", err, out, log)
	}
	f = newFake()
	f.linkErr = errors.New("not a name surrogate")
	if _, out, _ := runWith(t, f, map[string]string{"path": at("junction")}); out["type"] != "directory" {
		t.Errorf("an irregular folder that is no link: %q", out["type"])
	}
}

func TestMissing(t *testing.T) {
	f := newFake()
	err, out, _ := runWith(t, f, map[string]string{"path": at("nope.txt"), "checksum": "sha256"})
	if err != nil {
		t.Fatal(err)
	}
	want(t, out, map[string]string{"exists": "false"})
	if len(f.calls) != 1 {
		t.Errorf("calls %q; want only the lstat", f.calls)
	}
	for _, v := range []string{"false", "FALSE", ""} {
		if err, _, _ := runWith(t, newFake(), map[string]string{"path": at("nope.txt"), "failIfMissing": v}); err != nil {
			t.Errorf("failIfMissing %q: %v", v, err)
		}
	}
	err, out, _ = runWith(t, newFake(), map[string]string{"path": at("nope.txt"), "failIfMissing": "True"})
	if err == nil || !strings.Contains(err.Error(), "does not exist") || !strings.Contains(err.Error(), "failIfMissing") || len(out) != 0 {
		t.Errorf("failIfMissing true: %v %q", err, out)
	}
}

func TestReadErrors(t *testing.T) {
	f := newFake()
	f.lstatErr = errors.New("access is denied")
	if err, out, _ := runWith(t, f, map[string]string{"path": at("hello.txt")}); err == nil || !strings.Contains(err.Error(), "access is denied") || len(out) != 0 {
		t.Errorf("lstat error: %v %q", err, out)
	}

	f = newFake()
	f.ownerErr = errors.New("access is denied")
	err, out, log := runWith(t, f, map[string]string{"path": at("hello.txt")})
	if err != nil || out["owner"] != "" || out["exists"] != "true" || !strings.Contains(log, "type=warning]read the owner") {
		t.Errorf("owner error: %v %q\n%s", err, out, log)
	}

	f = newFake()
	f.openErr = errors.New("the file is in use")
	if err, _, _ := runWith(t, f, map[string]string{"path": at("hello.txt"), "checksum": "sha1"}); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Errorf("open error: %v", err)
	}
	f = newFake()
	f.readErr = errors.New("a device error")
	if err, _, _ := runWith(t, f, map[string]string{"path": at("hello.txt"), "checksum": "sha1"}); err == nil || !strings.Contains(err.Error(), "device error") {
		t.Errorf("read error: %v", err)
	}
}

func TestMaxSize(t *testing.T) {
	f := newFake()
	err, _, _ := runWith(t, f, map[string]string{"path": at("hello.txt"), "checksum": "sha256", "maxSize": "4"})
	if err == nil || !strings.Contains(err.Error(), "the input maxSize") || f.called("open") {
		t.Errorf("a file larger than maxSize: %v, calls %q", err, f.calls)
	}
	if err, out, _ := runWith(t, newFake(), map[string]string{"path": at("hello.txt"), "checksum": "md5", "maxSize": "5"}); err != nil || out["checksum"] == "" {
		t.Errorf("a file of exactly maxSize: %v", err)
	}
	// The file grew after the stat: the read stops after maxSize+1 bytes.
	f = newFake()
	f.data[at("hello.txt")] = strings.Repeat("x", 100)
	if err, _, _ := runWith(t, f, map[string]string{"path": at("hello.txt"), "checksum": "md5", "maxSize": "10"}); err == nil || !strings.Contains(err.Error(), "the input maxSize") {
		t.Errorf("a file that grew: %v", err)
	}
	// maxSize without a checksum is checked, and otherwise unused.
	if err, _, _ := runWith(t, newFake(), map[string]string{"path": at("hello.txt"), "maxSize": "1"}); err != nil {
		t.Errorf("maxSize 1 and no checksum: %v", err)
	}
}

// TestInjectionMarkersAreNames: such text is a legal Windows file name, and is only ever a path handed to the fake.
func TestInjectionMarkersAreNames(t *testing.T) {
	for _, name := range []string{"x;echo INJECTED", "$(echo INJECTED)", "x`y", "x'y", "x&echo INJECTED", "%COMSPEC%", "-x", "--help"} {
		f := newFake()
		err, out, _ := runWith(t, f, map[string]string{"path": at(name)})
		if err != nil || out["exists"] != "false" || len(f.calls) != 1 || f.calls[0] != "lstat "+at(name) {
			t.Errorf("%q: %v %q, calls %q", name, err, out, f.calls)
		}
	}
}

func TestAttributes(t *testing.T) {
	for a, w := range map[uint32]string{0: "", 0x27: "ReadOnly,Hidden,System,Archive", 0x80: "Normal", 0x2000: "NotContentIndexed",
		0x420: "Archive,ReparsePoint", 0x80000008: "0x80000008", 0x400021: "ReadOnly,Archive,RecallOnDataAccess", 0x200001: "ReadOnly,0x200000"} {
		if got := attributes(a); got != w {
			t.Errorf("attributes(%#x) = %q, want %q", a, got, w)
		}
	}
}

func TestZeroCreationTime(t *testing.T) {
	f := newFake()
	if _, out, _ := runWith(t, f, map[string]string{"path": at("cloud.txt")}); out["creationTime"] != "" {
		t.Errorf("a zero time: %q", out["creationTime"])
	}
}
