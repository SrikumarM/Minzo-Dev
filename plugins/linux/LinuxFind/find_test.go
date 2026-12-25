// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

var inputNames = []string{"PATHS", "PATTERNS", "EXCLUDES", "USEREGEX", "CONTAINS", "READWHOLEFILE", "FILETYPE", "AGE",
	"AGESTAMP", "SIZE", "RECURSE", "DEPTH", "HIDDEN", "FOLLOW", "GETCHECKSUM", "CHECKSUMALGORITHM", "MODE", "EXACTMODE",
	"ENCODING", "LIMIT"}

// tree makes the sample folder and returns its path.
//
//	a.log "hello\nworld\n" 0644, 10 days old    b.txt "abc" 0600    .hidden.log
//	sub/c.log 0755    sub/deep/d.log    .hdir/e.log    link -> a.log    dlink -> sub    sub/back -> ..
func tree(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs Linux links and modes")
	}
	dir := t.TempDir()
	for p, mode := range map[string]os.FileMode{"a.log": 0o644, "b.txt": 0o600, ".hidden.log": 0o644, "sub/c.log": 0o755, "sub/deep/d.log": 0o644, ".hdir/e.log": 0o644} {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		data := "x"
		switch p {
		case "a.log":
			data = "hello\nworld\n"
		case "b.txt":
			data = "abc"
		}
		if err := os.WriteFile(full, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(full, mode); err != nil { // past the umask
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-240 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "a.log"), old, old); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"link": "a.log", "dlink": "sub", "sub/back": ".."} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func setInputs(t *testing.T, kv ...string) {
	t.Helper()
	for _, k := range inputNames {
		t.Setenv("INPUT_"+k, "")
	}
	for i := 0; i < len(kv); i += 2 {
		t.Setenv("INPUT_"+kv[i], kv[i+1])
	}
}

// try finds in dir with the inputs and returns the matched paths relative to dir, and the result.
func try(t *testing.T, dir string, kv ...string) ([]string, result) {
	t.Helper()
	setInputs(t, append([]string{"PATHS", dir}, kv...)...)
	task.Out = &bytes.Buffer{}
	o, err := readInputs()
	if err != nil {
		t.Fatal(err)
	}
	res := find(o, time.Now())
	var got []string
	for _, e := range res.Files {
		rel, _ := filepath.Rel(dir, e.Path)
		got = append(got, rel)
	}
	if res.Matched != len(res.Files) {
		t.Fatalf("matched %d, files %d", res.Matched, len(res.Files))
	}
	return got, res
}

func same(t *testing.T, got []string, want ...string) {
	t.Helper()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestNames(t *testing.T) {
	dir := tree(t)
	got, res := try(t, dir)
	same(t, got, "a.log", "b.txt")
	if res.Examined != 5 { // a.log b.txt dlink link sub
		t.Errorf("examined %d", res.Examined)
	}
	got, _ = try(t, dir, "PATTERNS", "*.log")
	same(t, got, "a.log")
	got, _ = try(t, dir, "PATTERNS", "*.log", "RECURSE", "true")
	same(t, got, "a.log", "sub/c.log", "sub/deep/d.log")
	got, _ = try(t, dir, "PATTERNS", "*.log", "RECURSE", "true", "HIDDEN", "true")
	same(t, got, "a.log", ".hidden.log", "sub/c.log", "sub/deep/d.log", ".hdir/e.log")
	got, _ = try(t, dir, "PATTERNS", "*.log", "RECURSE", "true", "DEPTH", "2")
	same(t, got, "a.log", "sub/c.log")
	got, _ = try(t, dir, "PATTERNS", "*.log\n*.txt", "EXCLUDES", "a*")
	same(t, got, "b.txt")
	got, _ = try(t, dir, "PATTERNS", `[ab]\.(log|txt)`, "USEREGEX", "true")
	same(t, got, "a.log", "b.txt")
	got, _ = try(t, dir, "PATTERNS", `a{1,3}\.log`, "USEREGEX", "true", "RECURSE", "true")
	same(t, got, "a.log")
	got, _ = try(t, dir, "PATTERNS", `log`, "USEREGEX", "true") // the whole name must match
	same(t, got)
	got, _ = try(t, dir, "EXCLUDES", `.*\.txt`, "USEREGEX", "true")
	same(t, got, "a.log")
}

func TestTypesAndLinks(t *testing.T) {
	dir := tree(t)
	got, _ := try(t, dir, "FILETYPE", "directory", "RECURSE", "true")
	same(t, got, "sub", "sub/deep")
	got, _ = try(t, dir, "FILETYPE", "link", "RECURSE", "true")
	same(t, got, "link", "dlink", "sub/back")
	got, _ = try(t, dir, "FILETYPE", "any")
	same(t, got, "a.log", "b.txt", "link", "dlink", "sub")
	// follow: links are read as their targets and each folder is searched once, so the loop ends. dlink comes
	// before sub, so sub's entries are listed under dlink, and sub itself is listed but not searched again.
	got, _ = try(t, dir, "FILETYPE", "any", "RECURSE", "true", "FOLLOW", "true")
	same(t, got, "a.log", "b.txt", "link", "dlink", "dlink/c.log", "dlink/deep", "dlink/deep/d.log", "dlink/back", "sub")
	_, res := try(t, dir, "PATTERNS", "link", "FILETYPE", "file", "FOLLOW", "true")
	if len(res.Files) != 1 || res.Files[0].Type != "file" || res.Files[0].Size != 12 {
		t.Errorf("a followed link: %+v", res.Files)
	}
}

func TestContent(t *testing.T) {
	dir := tree(t)
	got, _ := try(t, dir, "CONTAINS", "wor")
	same(t, got, "a.log")
	got, _ = try(t, dir, "CONTAINS", "^world$")
	same(t, got, "a.log")
	got, _ = try(t, dir, "CONTAINS", "hello.world")
	same(t, got)
	got, _ = try(t, dir, "CONTAINS", "(?s)hello.world", "READWHOLEFILE", "true")
	same(t, got, "a.log")
	got, _ = try(t, dir, "CONTAINS", "^abc$", "FILETYPE", "any") // only files are read; others pass
	same(t, got, "b.txt", "link", "dlink", "sub")

	enc := t.TempDir()
	write := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(enc, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("latin", []byte("caf\xe9\n"))
	write("le", []byte{0xff, 0xfe, 'c', 0, 'a', 0, 'f', 0, 0xe9, 0, '\n', 0, 'x', 0})
	write("be", []byte{0, 'c', 0, 'a', 0, 'f', 0, 0xe9})
	long := bytes.Repeat([]byte("y"), 200<<10)
	write("long", append(long, "\nneedle\n"...))
	for e, want := range map[string]string{"latin-1": "latin", "utf-16le": "le", "utf-16be": "be"} {
		got, _ = try(t, enc, "CONTAINS", "^café$", "ENCODING", e)
		same(t, got, want)
	}
	got, _ = try(t, enc, "CONTAINS", "needle")
	same(t, got, "long")
}

func TestAgeSizeMode(t *testing.T) {
	dir := tree(t)
	got, _ := try(t, dir, "AGE", "5d")
	same(t, got, "a.log")
	got, _ = try(t, dir, "AGE", "-1w")
	same(t, got, "b.txt")
	got, _ = try(t, dir, "AGE", "-1H", "AGESTAMP", "ctime")
	same(t, got, "a.log", "b.txt")
	got, _ = try(t, dir, "AGE", "1h", "AGESTAMP", "atime")
	same(t, got, "a.log") // Chtimes set its atime too
	got, _ = try(t, dir, "SIZE", "4")
	same(t, got, "a.log")
	got, _ = try(t, dir, "SIZE", "-3b")
	same(t, got, "b.txt")
	got, _ = try(t, dir, "SIZE", "1k")
	same(t, got)
	got, _ = try(t, dir, "MODE", "0600")
	same(t, got, "b.txt")
	got, _ = try(t, dir, "MODE", "600", "EXACTMODE", "false")
	same(t, got, "a.log", "b.txt")
	got, _ = try(t, dir, "MODE", "0755", "RECURSE", "true", "PATTERNS", "*.log")
	same(t, got, "sub/c.log")
}

func TestDetails(t *testing.T) {
	dir := tree(t)
	_, res := try(t, dir, "PATTERNS", "a.log", "GETCHECKSUM", "true", "CHECKSUMALGORITHM", "sha256")
	sum := sha256.Sum256([]byte("hello\nworld\n"))
	e := res.Files[0]
	if e.Checksum != hex.EncodeToString(sum[:]) || e.Mode != "0644" || !e.IsReg || e.IsDir || e.Inode == 0 || e.Nlink != 1 || e.Owner == "" || e.Atime == "" {
		t.Errorf("entry %+v", e)
	}
	_, res = try(t, dir, "PATTERNS", "a.log", "GETCHECKSUM", "true")
	if len(res.Files[0].Checksum) != 40 {
		t.Errorf("default sha1: %q", res.Files[0].Checksum)
	}
	_, res = try(t, dir, "PATTERNS", "a.log", "CHECKSUMALGORITHM", "md5")
	if res.Files[0].Checksum != "" {
		t.Error("a checksum without getChecksum")
	}
	got, _ := try(t, dir, "FILETYPE", "any", "RECURSE", "true", "LIMIT", "3")
	if len(got) != 3 {
		t.Errorf("limit 3: %q", got)
	}
}

func TestSkippedPaths(t *testing.T) {
	dir := tree(t)
	setInputs(t, "PATHS", filepath.Join(dir, "nope")+"\n"+filepath.Join(dir, "a.log")+"\n"+dir+"\n"+filepath.Join(dir, "dlink"))
	var out bytes.Buffer
	task.Out = &out
	o, err := readInputs()
	if err != nil {
		t.Fatal(err)
	}
	res := find(o, time.Now())
	if len(res.SkippedPaths) != 2 || res.Matched != 3 || !strings.Contains(out.String(), "type=warning") {
		t.Fatalf("result %+v, log %s", res, out.String())
	}
}

// run writes the result file and the outputs through infoout, and needs MZ_TEMP.
func TestRun(t *testing.T) {
	dir := tree(t)
	setInputs(t, "PATHS", dir)
	t.Setenv("MZ_TEMP", "")
	task.Out = &bytes.Buffer{}
	if err := run(); err == nil || !strings.Contains(err.Error(), "MZ_TEMP") {
		t.Fatalf("error %v, want MZ_TEMP", err)
	}
	t.Setenv("MZ_TEMP", t.TempDir())
	var out bytes.Buffer
	task.Out = &out
	if err := run(); err != nil {
		t.Fatal(err)
	}
	outs := map[string]string{}
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[k] = v
		}
	}
	if outs["matched"] != "2" || outs["examined"] != "5" || outs["json"] == "" {
		t.Fatalf("outputs %v", outs)
	}
	b, err := os.ReadFile(outs["resultFile"])
	if err != nil {
		t.Fatal(err)
	}
	var res result
	if err := json.Unmarshal(b, &res); err != nil || len(res.Files) != 2 || res.Files[0].Path != filepath.Join(dir, "a.log") {
		t.Fatalf("result file %s: %v", b, err)
	}
}
