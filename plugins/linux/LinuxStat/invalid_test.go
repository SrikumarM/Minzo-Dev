// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails with an error naming it, and the sandbox stays as it was.
// LinuxStat makes no changing call at all, so there are no calls to record.
func TestInvalid(t *testing.T) {
	base := map[string]string{"PATH": "{dir}/f"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"path missing", w("PATH", ""), "path is required"},
		{"path spaces", w("PATH", "   "), "path is required"},
		{"path only a newline", w("PATH", "\n"), "path is required"},
		{"path only tabs", w("PATH", "\t\t"), "path is required"},
		{"path relative", w("PATH", "f"), "absolute path"},
		{"path dot slash", w("PATH", "./f"), "absolute path"},
		{"path dot", w("PATH", "."), "absolute path"},
		{"path dot dot", w("PATH", ".."), "absolute path"},
		{"path dot dot twice", w("PATH", "../.."), "absolute path"},
		{"path tilde", w("PATH", "~/f"), "absolute path"},
		{"path with a dot dot part", w("PATH", "{wd}/../../f"), "without .. parts"},
		{"path ending in dot dot", w("PATH", "{dir}/.."), "without .. parts"},
		{"path with a newline inside", w("PATH", "{dir}/f\n/etc/shadow"), "one line"},
		{"path with a tab inside", w("PATH", "{dir}/f\tx"), "one line"},
		{"path with an escape", w("PATH", "{dir}/f\x1b[31m"), "one line"},
		{"path with a DEL", w("PATH", "{dir}/f\x7f"), "one line"},
		{"path missing, failIfMissing", w("PATH", "{dir}/nope", "FAILIFMISSING", "true"), "does not exist"},
		{"follow yes", w("FOLLOW", "yes"), "input follow"},
		{"follow 1", w("FOLLOW", "1"), "input follow"},
		{"follow maybe", w("FOLLOW", "maybe"), "input follow"},
		{"failIfMissing yes", w("FAILIFMISSING", "yes"), "input failIfMissing"},
		{"failIfMissing 0", w("FAILIFMISSING", "0"), "input failIfMissing"},
		{"checksum sha3", w("CHECKSUM", "sha3"), "input checksum"},
		{"getMime yes", w("GETMIME", "yes"), "input getMime"},
		{"getAttributes 1", w("GETATTRIBUTES", "1"), "input getAttributes"},
		{"getSelinuxContext maybe", w("GETSELINUXCONTEXT", "maybe"), "input getSelinuxContext"},
		{"checksum crc32", w("CHECKSUM", "crc32"), "input checksum"},
		{"checksum two", w("CHECKSUM", "md5,sha1"), "input checksum"},
		{"checksum true", w("CHECKSUM", "true"), "input checksum"},
		{"maxSize abc", w("MAXSIZE", "abc"), "input maxSize"},
		{"maxSize -1", w("MAXSIZE", "-1"), "input maxSize"},
		{"maxSize 0", w("MAXSIZE", "0"), "input maxSize"},
		{"maxSize 1.5", w("MAXSIZE", "1.5"), "input maxSize"},
		{"maxSize 1e9", w("MAXSIZE", "1e9"), "input maxSize"},
		{"maxSize 0x10", w("MAXSIZE", "0x10"), "input maxSize"},
		{"maxSize 1GB", w("MAXSIZE", "1GB"), "input maxSize"},
		{"maxSize huge", w("MAXSIZE", strings.Repeat("9", 25)), "input maxSize"},
		{"maxSize below the file size", w("CHECKSUM", "sha256", "MAXSIZE", "1"), "more than maxSize"},
	}
	cases = append(cases, negtest.Inject("PATH", base, "input path")...)
	cases = append(cases, negtest.Inject("FOLLOW", base, "input follow")...)
	cases = append(cases, negtest.Inject("CHECKSUM", base, "input checksum")...)
	cases = append(cases, negtest.Inject("MAXSIZE", base, "input maxSize")...)
	cases = append(cases, negtest.Inject("FAILIFMISSING", base, "input failIfMissing")...)
	cases = append(cases, negtest.Inject("GETMIME", base, "input getMime")...)
	cases = append(cases, negtest.Inject("GETATTRIBUTES", base, "input getAttributes")...)
	cases = append(cases, negtest.Inject("GETSELINUXCONTEXT", base, "input getSelinuxContext")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		if err := os.WriteFile(filepath.Join(dir, "f"), []byte("a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r)
			return r.Changed, nil, err
		}
	})
}

// FuzzInputs: any inputs give success or an error, never a panic, a change, or an output after an error.
// {dir} in path is the sandbox; a valid path outside it is not read, so the fuzzer never reads the host.
func FuzzInputs(f *testing.F) {
	f.Add("{dir}/f", "", "", "", "")
	f.Add("{dir}/f", "false", "sha256", "2", "true")
	f.Add("{dir}/f", "true", "md5", "1", "")
	f.Add("{dir}/nope", "", "sha1", "", "true")
	f.Add("{dir}/l", "false", "", "", "")
	f.Add("{dir}", "", "sha256", "", "")
	f.Add("", "", "", "", "")
	f.Add("\n", "", "", "", "")
	f.Add("f", "yes", "sha512", "abc", "1")
	f.Add("{dir}/../f", "", "", "-1", "")
	f.Add("{dir}/f\nx", "", "", "0", "")
	f.Add("-x", "", "", strings.Repeat("9", 25), "")
	for _, p := range negtest.Injections {
		f.Add(p[1], p[1], p[1], p[1], p[1])
		f.Add("{dir}/"+p[1], "", "", "", "")
	}
	f.Fuzz(func(t *testing.T, path, follow, checksum, maxSize, failIfMissing string) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "f"), []byte("a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		os.Symlink("f", filepath.Join(dir, "l")) // may fail on Windows; the case then reads a missing path
		path = strings.ReplaceAll(path, "{dir}", dir)
		in := map[string]string{"PATH": path, "FOLLOW": follow, "CHECKSUM": checksum, "MAXSIZE": maxSize, "FAILIFMISSING": failIfMissing}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte, so the agent cannot pass one
			}
			t.Setenv("INPUT_"+k, v)
		}
		task.Out = io.Discard
		if o, err := readInputs(); err == nil {
			if rel, err := filepath.Rel(dir, o.path); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return
			}
		}
		before := negtest.Snapshot(t, dir)
		var out strings.Builder
		task.Out = &out
		r := &task.Run{}
		err := run(r)
		if r.Changed {
			t.Fatal("the run reported a change")
		}
		if err != nil && strings.Contains(out.String(), "setvariable") {
			t.Fatalf("a failed run set outputs: %s", out.String())
		}
		if after := negtest.Snapshot(t, dir); after != before {
			t.Fatalf("the sandbox changed:\n%s\nwas:\n%s", after, before)
		}
	})
}
