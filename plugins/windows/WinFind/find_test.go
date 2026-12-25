// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

// root is an absolute folder on this OS; the fake never touches it.
var root = filepath.Join(filepath.VolumeName(os.TempDir())+string(os.PathSeparator), "mz-find")

func at(parts ...string) string { return filepath.Join(append([]string{root}, parts...)...) }

var (
	fixedNow = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	made     = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
)

func mkFile(size int64, age time.Duration, attrs uint32) entry {
	t := fixedNow.Add(-age)
	return entry{Mode: 0o666, Size: size, Attrs: attrs, Created: made, Accessed: t, Modified: t}
}

func dir(attrs uint32) entry {
	return entry{Mode: fs.ModeDir | 0o777, Attrs: attrDirectory | attrs, Created: made, Accessed: made, Modified: made}
}

// fake is a read-only tree of the paths in nodes; links resolve as Windows would. It records every call.
type fake struct {
	nodes    map[string]entry
	links    map[string]string
	readErr  map[string]error
	data     map[string]string
	ownerErr error
	openErr  error
	calls    []string
}

func (f *fake) rec(op, p string) { f.calls = append(f.calls, op+" "+p) }

// resolve replaces every link in p by its target, at most 40 times, as a real resolve gives up on a loop.
func (f *fake) resolve(p string) (string, error) {
	rel, err := filepath.Rel(root, p)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", errors.New("outside the fake")
	}
	cur, hops := root, 0
	for _, seg := range strings.Split(rel, string(os.PathSeparator)) {
		if seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		for t, ok := f.links[cur]; ok; t, ok = f.links[cur] {
			if hops++; hops > 40 {
				return "", errors.New("too many links")
			}
			cur = t
		}
	}
	return cur, nil
}

func (f *fake) Lstat(p string) (entry, error) {
	f.rec("lstat", p)
	e, ok := f.nodes[p]
	if !ok {
		return entry{}, &fs.PathError{Op: "lstat", Path: p, Err: fs.ErrNotExist}
	}
	e.Name = filepath.Base(p)
	return e, nil
}

func (f *fake) ReadDir(d string) ([]entry, error) {
	f.rec("readdir", d)
	real, err := f.resolve(d)
	if err != nil {
		return nil, err
	}
	if err := f.readErr[real]; err != nil {
		return nil, err
	}
	var out []entry
	for p, e := range f.nodes {
		if filepath.Dir(p) == real && p != real {
			e.Name = filepath.Base(p)
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b entry) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func (f *fake) Readlink(p string) (string, error) {
	f.rec("readlink", p)
	real, err := f.resolve(filepath.Dir(p))
	if err != nil {
		return "", err
	}
	if t, ok := f.links[filepath.Join(real, filepath.Base(p))]; ok {
		return t, nil
	}
	return "", errors.New("not a link")
}

func (f *fake) Real(p string) (string, error) { f.rec("real", p); return f.resolve(p) }

func (f *fake) Owner(p string) (string, error) {
	f.rec("owner", p)
	if f.ownerErr != nil {
		return "", f.ownerErr
	}
	return `BUILTIN\Administrators`, nil
}

func (f *fake) Open(p string) (io.ReadCloser, error) {
	f.rec("open", p)
	if f.openErr != nil {
		return nil, f.openErr
	}
	real, err := f.resolve(p)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(strings.NewReader(f.data[real])), nil
}

func (f *fake) count(op string) int {
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, op+" ") {
			n++
		}
	}
	return n
}

func newFake() *fake {
	return &fake{
		nodes: map[string]entry{
			root:                       dir(0),
			at("a.log"):                mkFile(10, 240*time.Hour, attrArchive),
			at("b.txt"):                mkFile(2000, time.Hour, attrArchive),
			at("B.LOG"):                mkFile(5, 48*time.Hour, attrReadOnly|attrArchive),
			at(".hidden.log"):          mkFile(1, time.Hour, attrHidden),
			at("hiddendir"):            dir(attrHidden),
			at("hiddendir", "x.log"):   mkFile(1, time.Hour, 0),
			at("cloud.log"):            {Mode: fs.ModeIrregular, Size: 100, Attrs: 0x400420, Modified: fixedNow, Accessed: fixedNow, Created: made},
			at("linkfile"):             {Mode: fs.ModeSymlink | 0o666, Attrs: 0x420, Modified: fixedNow, Created: made},
			at("junc"):                 {Mode: fs.ModeIrregular, Attrs: 0x410, Modified: fixedNow, Created: made},
			at("denied"):               dir(0),
			at("sub"):                  dir(0),
			at("sub", "c.log"):         mkFile(3, time.Hour, attrArchive),
			at("sub", "deep"):          dir(0),
			at("sub", "deep", "d.log"): mkFile(4, time.Hour, attrArchive),
			at("sub", "deep", "up"):    {Mode: fs.ModeSymlink | 0o666, Attrs: 0x410, Modified: fixedNow, Created: made},
		},
		links:   map[string]string{at("linkfile"): at("a.log"), at("junc"): at("sub"), at("sub", "deep", "up"): root},
		readErr: map[string]error{at("denied"): errors.New("Access is denied.")},
		data:    map[string]string{at("a.log"): "hello", at("b.txt"): "", at("B.LOG"): "x", at("sub", "c.log"): "c", at("sub", "deep", "d.log"): "d"},
	}
}

var inputNames = []string{"paths", "patterns", "excludes", "useRegex", "caseSensitive", "fileType", "age", "ageStamp", "size",
	"recurse", "depth", "hidden", "follow", "getChecksum", "checksumAlgorithm"}

type outcome struct {
	err     error
	outs    map[string]string
	res     result
	logs    string
	tempDir string
}

// runWith runs the task on f with inputs (paths defaults to root) and returns what it set.
func runWith(t *testing.T, f *fake, inputs map[string]string) outcome {
	t.Helper()
	if _, ok := inputs["paths"]; !ok {
		inputs["paths"] = root
	}
	for _, k := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(k), inputs[k])
	}
	o := outcome{outs: map[string]string{}, tempDir: t.TempDir()}
	t.Setenv("MZ_TEMP", o.tempDir)
	old := now
	now = func() time.Time { return fixedNow }
	var buf bytes.Buffer
	task.Out = &buf
	t.Cleanup(func() { task.Out, now = os.Stdout, old })
	o.err = run(f)
	o.logs = buf.String()
	unescape := strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")
	for _, line := range strings.Split(o.logs, "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			name, value, _ := strings.Cut(rest, ";isOutput=true]")
			o.outs[name] = unescape.Replace(value)
		}
	}
	if o.err == nil {
		b, err := os.ReadFile(o.outs["resultFile"])
		if err != nil || json.Unmarshal(b, &o.res) != nil || o.outs["json"] != string(b) {
			t.Fatalf("result file %q: %v; json output %q", o.outs["resultFile"], err, o.outs["json"])
		}
	}
	return o
}

func paths(r result) []string {
	var out []string
	for _, f := range r.Files {
		rel, _ := filepath.Rel(root, f.Path)
		out = append(out, filepath.ToSlash(rel))
	}
	return out
}

func TestFind(t *testing.T) {
	for _, tc := range []struct {
		name     string
		inputs   map[string]string
		want     []string
		examined int
	}{
		{"defaults: files at the top, no hidden, no links", map[string]string{}, []string{"B.LOG", "a.log", "b.txt", "cloud.log"}, 8},
		{"wildcard ignores case", map[string]string{"patterns": "*.log"}, []string{"B.LOG", "a.log", "cloud.log"}, 8},
		{"wildcard with case", map[string]string{"patterns": "*.log", "caseSensitive": "true"}, []string{"a.log", "cloud.log"}, 8},
		{"two patterns, a blank line and CRLF", map[string]string{"patterns": "a.*\r\n\r\n*.TXT\r\n"}, []string{"a.log", "b.txt"}, 8},
		{"set and question mark", map[string]string{"patterns": "[ab].???"}, []string{"B.LOG", "a.log", "b.txt"}, 8},
		{"regex in the name", map[string]string{"patterns": `^b\.`, "useRegex": "true"}, []string{"B.LOG", "b.txt"}, 8},
		{"regex with case", map[string]string{"patterns": `^b\.`, "useRegex": "true", "caseSensitive": "true"}, []string{"b.txt"}, 8},
		{"regex with a comma", map[string]string{"patterns": `^.{1,5}$`, "useRegex": "true"}, []string{"B.LOG", "a.log", "b.txt"}, 8},
		{"excludes", map[string]string{"excludes": "a*\nCLOUD*"}, []string{"B.LOG", "b.txt"}, 8},
		{"regex excludes", map[string]string{"excludes": `log$`, "useRegex": "true"}, []string{"b.txt"}, 8},
		{"folders", map[string]string{"fileType": "directory"}, []string{"denied", "sub"}, 8},
		{"links", map[string]string{"fileType": "link"}, []string{"junc", "linkfile"}, 8},
		{"any", map[string]string{"fileType": "ANY", "patterns": "[jl]*"}, []string{"junc", "linkfile"}, 8},
		{"recurse", map[string]string{"recurse": "true"}, []string{"B.LOG", "a.log", "b.txt", "cloud.log", "sub/c.log", "sub/deep/d.log"}, 12},
		{"recurse depth 1", map[string]string{"recurse": "true", "depth": "1"}, []string{"B.LOG", "a.log", "b.txt", "cloud.log"}, 8},
		{"recurse depth 2", map[string]string{"recurse": "true", "depth": "2"}, []string{"B.LOG", "a.log", "b.txt", "cloud.log", "sub/c.log"}, 10},
		{"recurse links not followed", map[string]string{"recurse": "true", "fileType": "link"}, []string{"junc", "linkfile", "sub/deep/up"}, 12},
		// junc sorts before sub, so sub's entries are found through junc and sub, the same folder, is searched once;
		// sub/deep/up points back to the root, which is not searched again.
		{"follow", map[string]string{"recurse": "true", "follow": "true"}, []string{"B.LOG", "a.log", "b.txt", "cloud.log", "junc/c.log", "junc/deep/d.log"}, 12},
		{"hidden", map[string]string{"hidden": "true", "recurse": "true", "patterns": "*.log"},
			[]string{".hidden.log", "B.LOG", "a.log", "cloud.log", "hiddendir/x.log", "sub/c.log", "sub/deep/d.log"}, 15},
		{"at least 5 days old", map[string]string{"age": "5d"}, []string{"a.log"}, 8},
		{"at least 2 days old, in hours", map[string]string{"age": "48H"}, []string{"B.LOG", "a.log"}, 8},
		{"at most 2 hours old", map[string]string{"age": "-2h"}, []string{"b.txt", "cloud.log"}, 8},
		{"age in weeks from creation", map[string]string{"age": "1w", "ageStamp": "ctime"}, []string{"B.LOG", "a.log", "b.txt", "cloud.log"}, 8},
		{"age 0 seconds", map[string]string{"age": "0"}, []string{"B.LOG", "a.log", "b.txt", "cloud.log"}, 8},
		{"access time", map[string]string{"age": "-1m", "ageStamp": "atime"}, []string{"cloud.log"}, 8},
		{"folders by age", map[string]string{"age": "30d", "fileType": "directory"}, []string{"denied", "sub"}, 8},
		{"at least 1 KiB", map[string]string{"size": "1k"}, []string{"b.txt"}, 8},
		{"at most 10 bytes", map[string]string{"size": "-10"}, []string{"B.LOG", "a.log"}, 8},
		{"size with b", map[string]string{"size": "-5b"}, []string{"B.LOG"}, 8},
		{"size does not test folders", map[string]string{"size": "1t", "fileType": "directory"}, []string{"denied", "sub"}, 8},
		{"two paths and a missing one", map[string]string{"paths": at("sub") + "\n" + at("gone") + "\n" + at("sub", "deep")}, []string{"sub/c.log", "sub/deep/d.log"}, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			o := runWith(t, f, tc.inputs)
			if o.err != nil {
				t.Fatal(o.err)
			}
			if got := paths(o.res); !slices.Equal(got, tc.want) {
				t.Errorf("found %q, want %q", got, tc.want)
			}
			if o.res.Examined != tc.examined || o.res.Matched != len(tc.want) {
				t.Errorf("examined %d matched %d, want %d and %d", o.res.Examined, o.res.Matched, tc.examined, len(tc.want))
			}
			if o.outs["matched"] != strconv.Itoa(len(tc.want)) || o.outs["examined"] != strconv.Itoa(tc.examined) || o.outs["changed"] != "" {
				t.Errorf("outputs %q", o.outs)
			}
		})
	}
}

func TestRecord(t *testing.T) {
	f := newFake()
	o := runWith(t, f, map[string]string{"fileType": "any", "checksumAlgorithm": "SHA256"})
	if o.err != nil {
		t.Fatal(o.err)
	}
	by := map[string]file{}
	for _, r := range o.res.Files {
		by[r.Filename] = r
	}
	a := by["a.log"]
	if a.Path != at("a.log") || a.Extension != ".log" || a.Size == nil || *a.Size != 10 || a.Owner != `BUILTIN\Administrators` ||
		a.Checksum != "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" || !a.IsReg || a.IsDir || a.IsLnk ||
		!a.IsArchive || a.IsReadOnly || a.Attributes != "Archive" || !a.Exists ||
		a.LastWriteTime != float64(fixedNow.Add(-240*time.Hour).Unix()) || a.CreationTime != float64(made.Unix()) {
		t.Errorf("a.log: %+v", a)
	}
	if b := by["B.LOG"]; !b.IsReadOnly || b.Attributes != "ReadOnly, Archive" {
		t.Errorf("B.LOG: %+v", b)
	}
	if b := by["b.txt"]; b.Checksum != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Errorf("an empty file's sha256: %+v", b)
	}
	if c := by["cloud.log"]; c.Checksum != "" || c.IsLnk || !c.IsReg || c.Attributes != "Archive, ReparsePoint, RecallOnDataAccess" {
		t.Errorf("cloud.log: %+v", c)
	}
	if l := by["linkfile"]; !l.IsLnk || l.IsJunction || l.IsReg || l.LnkTarget != at("a.log") || l.Size != nil || l.Checksum != "" {
		t.Errorf("linkfile: %+v", l)
	}
	if j := by["junc"]; !j.IsLnk || !j.IsJunction || !j.IsDir || j.LnkTarget != at("sub") || j.Size != nil {
		t.Errorf("junc: %+v", j)
	}
	if s := by["sub"]; !s.IsDir || s.IsLnk || s.IsReg || s.Extension != "" || s.Attributes != "Directory" {
		t.Errorf("sub: %+v", s)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "open ") && c != "open "+at("a.log") && c != "open "+at("b.txt") && c != "open "+at("B.LOG") {
			t.Errorf("opened %s: only files are read, and not cloud files", c)
		}
	}
	if !strings.Contains(o.logs, "Found 8 of the 8 entries examined") {
		t.Errorf("log: %q", o.logs)
	}
}

func TestNoChecksum(t *testing.T) {
	f := newFake()
	o := runWith(t, f, map[string]string{"getChecksum": "false", "recurse": "true"})
	if o.err != nil || f.count("open") != 0 {
		t.Fatalf("%v, calls %q", o.err, f.calls)
	}
	for _, r := range o.res.Files {
		if r.Checksum != "" {
			t.Errorf("%s has a checksum", r.Path)
		}
	}
	f = newFake()
	o = runWith(t, f, map[string]string{"patterns": "a.log", "checksumAlgorithm": "md5"})
	if o.err != nil || o.res.Files[0].Checksum != "5d41402abc4b2a76b9719d911017c592" {
		t.Errorf("md5: %v %+v", o.err, o.res.Files)
	}
	o = runWith(t, newFake(), map[string]string{"patterns": "a.log"})
	if o.res.Files[0].Checksum != "aaf4c61ddcc5e8a2dabede0f3b482cd9aea9434d" {
		t.Errorf("the default is sha1: %+v", o.res.Files)
	}
}

func TestWarnings(t *testing.T) {
	f := newFake()
	f.openErr = errors.New("the file is in use")
	f.ownerErr = errors.New("access denied")
	o := runWith(t, f, map[string]string{"paths": at("gone") + "\n" + at("a.log") + "\n" + at("denied") + "\n" + root})
	if o.err != nil {
		t.Fatal(o.err)
	}
	for _, w := range []string{"gone does not exist", "a.log is not a folder", "denied: Access is denied.", "the file is in use"} {
		if !strings.Contains(o.logs, w) {
			t.Errorf("no warning %q in %q", w, o.logs)
		}
	}
	if o.res.Matched != 4 || o.res.Files[0].Owner != "" || o.res.Files[0].Checksum != "" {
		t.Errorf("result %+v", o.res)
	}
}

// TestNothingFound: the result still lists files as an empty array, not null.
func TestNothingFound(t *testing.T) {
	o := runWith(t, newFake(), map[string]string{"paths": at("gone")})
	if o.err != nil || o.outs["matched"] != "0" || o.outs["examined"] != "0" || !strings.Contains(o.outs["json"], `"files":[]`) {
		t.Errorf("%v %q", o.err, o.outs)
	}
}

// TestLinkLoopOnly: a folder that is only a loop of links back to itself ends.
func TestLinkLoopOnly(t *testing.T) {
	f := newFake()
	f.nodes[at("sub", "deep", "self")] = entry{Mode: fs.ModeSymlink, Attrs: 0x410}
	f.links[at("sub", "deep", "self")] = at("sub", "deep")
	delete(f.nodes, at("sub", "deep", "up"))
	o := runWith(t, f, map[string]string{"paths": at("sub"), "recurse": "true", "follow": "true", "fileType": "link"})
	if o.err != nil || !slices.Equal(paths(o.res), []string{"sub/deep/self"}) {
		t.Errorf("%v %q", o.err, paths(o.res))
	}
	if f.count("readdir") != 2 {
		t.Errorf("%d folder reads: %q", f.count("readdir"), f.calls)
	}
}

func TestAttributes(t *testing.T) {
	if got := attributes(0x2 | 0x4 | 0x10 | 0x800000); got != "Hidden, System, Directory, 0x800000" {
		t.Errorf("attributes: %q", got)
	}
	if attributes(0) != "" {
		t.Error("no bits")
	}
}
