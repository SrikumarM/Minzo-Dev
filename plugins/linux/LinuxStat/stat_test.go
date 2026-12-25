// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

// try runs the task with inputs (PATH joined to dir) and returns the outputs it set, its log and its error.
// Every run must report changed=false: the task never changes anything.
func try(t *testing.T, dir string, inputs ...string) (map[string]string, string, error) {
	t.Helper()
	var out bytes.Buffer
	task.Out = &out
	for _, k := range []string{"PATH", "FOLLOW", "CHECKSUM", "MAXSIZE", "FAILIFMISSING", "GETMIME", "GETATTRIBUTES", "GETSELINUXCONTEXT"} {
		t.Setenv("INPUT_"+k, "")
	}
	for i := 0; i < len(inputs); i += 2 {
		v := inputs[i+1]
		if inputs[i] == "PATH" {
			v = filepath.Join(dir, v)
		}
		t.Setenv("INPUT_"+inputs[i], v)
	}
	r := &task.Run{}
	err := run(r)
	if r.Changed {
		t.Fatal("the run reported a change")
	}
	got := map[string]string{}
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			got[k] = v
		}
	}
	if err == nil && len(got) != len(outputs) {
		t.Fatalf("set %d outputs, want %d: %v", len(got), len(outputs), got)
	}
	if err != nil && len(got) != 0 {
		t.Fatalf("a failed run set outputs: %v", got)
	}
	return got, out.String(), err
}

func want(t *testing.T, got map[string]string, kv ...string) {
	t.Helper()
	for i := 0; i < len(kv); i += 2 {
		if got[kv[i]] != kv[i+1] {
			t.Errorf("%s = %q, want %q", kv[i], got[kv[i]], kv[i+1])
		}
	}
}

func write(t *testing.T, p, data string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(data), 0o640); err != nil {
		t.Fatal(err)
	}
}

func TestFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	write(t, p, "hello\n")
	when := time.Date(2026, 3, 4, 5, 6, 7, 0, time.FixedZone("x", 3600))
	if err := os.Chtimes(p, when, when); err != nil {
		t.Fatal(err)
	}
	mode := "0640"
	if runtime.GOOS == "windows" {
		mode = "0666"
	}
	for range 2 { // a second run reads the same and changes nothing
		got, _, err := try(t, dir, "PATH", "f")
		if err != nil {
			t.Fatal(err)
		}
		want(t, got, "exists", "true", "type", "file", "size", "6", "mode", mode, "mtime", "2026-03-04T04:06:07Z", "linkTarget", "", "checksum", "")
	}
	for algo, sum := range map[string]string{
		"sha256": "5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03",
		"SHA1":   "f572d396fae9206628714fb2ce00f72e94f2258f",
		"md5":    "b1946ac92492d2347c6235b4d2611184",
		"sha224": "2d6d67d91d0badcdd06cbbba1fe11538a68a37ec9c2e26457ceff12b",
		"sha384": "1d0f284efe3edea4b9ca3bd514fa134b17eae361ccc7a1eefeff801b9bd6604e01f21f6bf249ef030599f0c218f2ba8c",
		"sha512": "e7c22b994c59d9cf2b48e549b1e24666636045930d3da7c1acb299d1c3b7f931f94aae41edda2c2b207a36e10f8bcb8d45223e54878f5b316e7ce3b6bc019629",
		"none":   "",
	} {
		got, _, err := try(t, dir, "PATH", "f", "CHECKSUM", algo)
		if err != nil {
			t.Fatal(algo, err)
		}
		want(t, got, "checksum", sum)
	}
	if bytes, _ := os.ReadFile(p); string(bytes) != "hello\n" {
		t.Fatal("the file changed")
	}
}

func TestMaxSize(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f"), "0123456789")
	if _, _, err := try(t, dir, "PATH", "f", "CHECKSUM", "sha256", "MAXSIZE", "9"); err == nil || !strings.Contains(err.Error(), "more than maxSize (9)") {
		t.Fatalf("err %v, want more than maxSize", err)
	}
	if got, _, err := try(t, dir, "PATH", "f", "CHECKSUM", "md5", "MAXSIZE", "10"); err != nil || got["checksum"] != "781e5e245d69b566979b86e28d23f2c7" {
		t.Fatal(got, err)
	}
	if _, _, err := try(t, dir, "PATH", "f", "MAXSIZE", "1"); err != nil {
		t.Fatal("maxSize without a checksum:", err)
	}
	// A file that grows after the stat is caught by the limit on the read.
	o := opts{path: filepath.Join(dir, "f"), algo: "sha256", maxSize: 4}
	if _, err := sum(o); err == nil || !strings.Contains(err.Error(), "more than maxSize") {
		t.Fatalf("sum err %v", err)
	}
}

func TestDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "d"), 0o750); err != nil {
		t.Fatal(err)
	}
	got, log, err := try(t, dir, "PATH", "d", "CHECKSUM", "sha256")
	if err != nil {
		t.Fatal(err)
	}
	want(t, got, "exists", "true", "type", "directory", "checksum", "")
	if !strings.Contains(log, "No checksum") {
		t.Errorf("log %q does not say why there is no checksum", log)
	}
	if runtime.GOOS != "windows" {
		want(t, got, "mode", "0750")
	}
}

func TestMissing(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"nope", "x;echo INJECTED", "$(echo INJECTED)", "a b/c"} {
		got, _, err := try(t, dir, "PATH", p, "CHECKSUM", "sha256")
		if err != nil {
			t.Fatal(p, err)
		}
		for _, k := range outputs {
			if v := got[k]; k == "exists" && v != "false" || k != "exists" && v != "" {
				t.Errorf("%s: %s = %q", p, k, v)
			}
		}
		if _, _, err := try(t, dir, "PATH", p, "FAILIFMISSING", "true"); err == nil || !strings.Contains(err.Error(), "does not exist") {
			t.Errorf("%s with failIfMissing: err %v", p, err)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("the folder got %d entries", len(entries))
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skip("cannot make a symbolic link here:", err)
	}
}

func TestLink(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f"), "hello\n")
	symlink(t, "f", filepath.Join(dir, "l"))
	got, _, err := try(t, dir, "PATH", "l", "CHECKSUM", "md5")
	if err != nil {
		t.Fatal(err)
	}
	want(t, got, "exists", "true", "type", "file", "size", "6", "linkTarget", "f", "checksum", "b1946ac92492d2347c6235b4d2611184")

	got, _, err = try(t, dir, "PATH", "l", "CHECKSUM", "md5", "FOLLOW", "false")
	if err != nil {
		t.Fatal(err)
	}
	want(t, got, "exists", "true", "type", "link", "linkTarget", "f", "checksum", "")
	if runtime.GOOS != "windows" {
		want(t, got, "size", "1") // a link's size is the length of its target
	}
}

func TestDanglingLink(t *testing.T) {
	dir := t.TempDir()
	symlink(t, "gone", filepath.Join(dir, "l"))
	got, log, err := try(t, dir, "PATH", "l")
	if err != nil {
		t.Fatal(err)
	}
	want(t, got, "exists", "false", "type", "", "linkTarget", "")
	if !strings.Contains(log, "which does not exist") {
		t.Errorf("log %q", log)
	}
	if _, _, err := try(t, dir, "PATH", "l", "FAILIFMISSING", "true"); err == nil || !strings.Contains(err.Error(), "a link to gone, which does not exist") {
		t.Errorf("err %v", err)
	}
	got, _, err = try(t, dir, "PATH", "l", "FOLLOW", "false", "FAILIFMISSING", "true")
	if err != nil {
		t.Fatal(err)
	}
	want(t, got, "exists", "true", "type", "link", "linkTarget", "gone")
}

func TestFollowDefaultsToTrue(t *testing.T) {
	t.Setenv("INPUT_PATH", filepath.Join(t.TempDir(), "x"))
	t.Setenv("INPUT_FOLLOW", "")
	t.Setenv("INPUT_CHECKSUM", "")
	t.Setenv("INPUT_MAXSIZE", "")
	t.Setenv("INPUT_FAILIFMISSING", "")
	o, err := readInputs()
	if err != nil || !o.follow || o.algo != "none" || o.maxSize != 1<<30 || o.failIfMissing {
		t.Fatalf("%+v %v", o, err)
	}
}

func TestMime(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "text"), "hello\n")
	write(t, filepath.Join(dir, "bin"), "\x7fELF\x02\x01\x01\x00\x00\x00")
	write(t, filepath.Join(dir, "png"), "\x89PNG\r\n\x1a\n0000")
	write(t, filepath.Join(dir, "empty"), "")
	os.Mkdir(filepath.Join(dir, "d"), 0o755)
	for name, w := range map[string][2]string{"text": {"text/plain", "utf-8"}, "bin": {"application/octet-stream", "binary"},
		"png": {"image/png", "binary"}, "empty": {"inode/x-empty", "binary"}, "d": {"inode/directory", "binary"}} {
		got, _, err := try(t, dir, "PATH", name, "GETMIME", "true")
		if err != nil {
			t.Fatal(name, err)
		}
		want(t, got, "mimeType", w[0], "charset", w[1])
	}
	got, _, err := try(t, dir, "PATH", "text")
	if err != nil {
		t.Fatal(err)
	}
	want(t, got, "mimeType", "", "charset", "", "attrFlags", "", "attributes", "", "selinuxContext", "")
}

func TestDecodeFlags(t *testing.T) {
	for flags, w := range map[uint32][2]string{0: {"", ""}, 0x80000: {"e", "extents"},
		0x10 | 0x20 | 0x80000: {"iae", "immutable,append_only,extents"}, 0x80 | 0x40: {"dA", "no_dump,no_atime"}} {
		if l, n := decodeFlags(flags); l != w[0] || n != w[1] {
			t.Errorf("decodeFlags(%#x) = %q %q, want %q %q", flags, l, n, w[0], w[1])
		}
	}
}
