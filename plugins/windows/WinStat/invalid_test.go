// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every bad input fails before WinStat reads anything, so the fake records no call at all,
// not even an lstat. The work folder is a temp folder holding victim.txt, so a relative path that got
// through would show there.
func TestInvalidInputs(t *testing.T) {
	tmp := t.TempDir()
	t.Chdir(tmp)
	os.WriteFile(filepath.Join(tmp, "victim.txt"), []byte("keep"), 0o644)
	sep := string(os.PathSeparator)
	good := at("hello.txt")
	with := func(kv ...string) map[string]string {
		m := map[string]string{"path": good, "checksum": "sha256"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []checktest.Case{
		{"path missing", map[string]string{}, "path is required"},
		{"path empty", with("path", ""), "path is required"},
		{"path spaces", with("path", "   "), "path is required"},
		{"path newline only", with("path", "\n"), "path is required"},
		{"path tabs and newlines", with("path", "\t\r\n"), "path is required"},
		{"relative", with("path", "victim.txt"), "the input path"},
		{"relative with a leading dash", with("path", "-victim.txt"), "the input path"},
		{"relative injection", with("path", "x;echo INJECTED"), "the input path"},
		{"relative subshell", with("path", "$(echo INJECTED)"), "the input path"},
		{"dot", with("path", "."), "the input path"},
		{"dot dot", with("path", ".."), "the input path"},
		{"dot dot segment", with("path", root+sep+"sub"+sep+".."+sep+"hello.txt"), "the input path"},
		{"dot segment", with("path", root+sep+"."+sep+"hello.txt"), "the input path"},
		{"device CON", with("path", at("CON")), "the input path"},
		{"device nul.txt", with("path", at("nul.txt")), "the input path"},
		{"device COM1 folder", with("path", at("com1"+sep+"x")), "the input path"},
		{"device path", with("path", `\\.\PhysicalDrive0`), "the input path"},
		{"long path prefix", with("path", `\\?\C:\Windows`), "the input path"},
		{"alternate data stream", with("path", good+":hidden"), "the input path"},
		{"name too long", with("path", at(strings.Repeat("n", 256))), "the input path"},
		{"newline in the path", with("path", at("a\nb.txt")), "the input path"},
		{"tab in the path", with("path", at("a\tb.txt")), "the input path"},
		{"carriage return in the path", with("path", at("a\rb")), "the input path"},
		{"checksum unknown", with("checksum", "sha224"), "the input checksum"},
		{"checksum spelled out", with("checksum", "SHA-256"), "the input checksum"},
		{"checksum injection", with("checksum", "sha256;echo INJECTED"), "the input checksum"},
		{"checksum leading dash", with("checksum", "-sha256"), "the input checksum"},
		{"checksum two", with("checksum", "md5,sha1"), "the input checksum"},
		{"checksum newline", with("checksum", "md5\nsha1"), "the input checksum"},
		{"maxSize letters", with("maxSize", "abc"), "the input maxSize"},
		{"maxSize negative", with("maxSize", "-1"), "the input maxSize"},
		{"maxSize zero", with("maxSize", "0"), "the input maxSize"},
		{"maxSize huge", with("maxSize", "99999999999999999999"), "the input maxSize"},
		{"maxSize decimal", with("maxSize", "1.5"), "the input maxSize"},
		{"maxSize exponent", with("maxSize", "1e9"), "the input maxSize"},
		{"maxSize hex", with("maxSize", "0x10"), "the input maxSize"},
		{"maxSize with a unit", with("maxSize", "1GB"), "the input maxSize"},
		{"maxSize injection", with("maxSize", "10;echo INJECTED"), "the input maxSize"},
		{"maxSize bad without a checksum", with("checksum", "none", "maxSize", "-5"), "the input maxSize"},
		{"failIfMissing yes", with("failIfMissing", "yes"), "the input failIfMissing"},
		{"failIfMissing 1", with("failIfMissing", "1"), "the input failIfMissing"},
		{"failIfMissing injection", with("failIfMissing", "true;echo INJECTED"), "the input failIfMissing"},
		{"follow yes", with("follow", "yes"), "the input follow"},
		{"follow injection", with("follow", "true;echo INJECTED"), "the input follow"},
		{"getSize 1", with("getSize", "1"), "the input getSize"},
		{"getSize newline", with("getSize", "true\nfalse"), "the input getSize"},
		// The first bad input is named, and a bad checksum fails also when the path is missing.
		{"bad checksum on a missing path", with("path", at("nope"), "checksum", "crc32", "failIfMissing", "true"), "the input checksum"},
		{"bad path and checksum", with("path", "rel", "checksum", "crc32"), "the input path"},
	}
	for _, c := range `<>|?*"` {
		cases = append(cases, checktest.Case{Name: "reserved " + string(c), Inputs: with("path", at("a"+string(c)+"b")), Want: "the input path"})
	}
	if runtime.GOOS == "windows" {
		cases = append(cases,
			checktest.Case{Name: "drive relative", Inputs: with("path", `C:victim.txt`), Want: "the input path"},
			checktest.Case{Name: "rooted without a drive", Inputs: with("path", `\Windows\notepad.exe`), Want: "the input path"},
			checktest.Case{Name: "share with dot dot", Inputs: with("path", `\\mz-invalid.invalid\share\..\x`), Want: "the input path"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		before := checktest.Snapshot(tmp)
		f := newFake()
		err := run(r, f)
		if after := checktest.Snapshot(tmp); after != before {
			f.calls = append(f.calls, "files changed:\n"+after)
		}
		return f.calls, err
	})
}

// TestNUL: an environment variable cannot hold NUL, so the agent never passes one; the path check refuses it anyway.
func TestNUL(t *testing.T) {
	if err := check.Path("path", at("a\x00b")); err == nil || !strings.Contains(err.Error(), "the input path") {
		t.Errorf("NUL in the path: %v", err)
	}
}

// FuzzInputs: any inputs either succeed or fail, never count as changed, and a failing input check means no read at all.
func FuzzInputs(f *testing.F) {
	f.Add(at("hello.txt"), "sha256", "1073741824", "false")
	f.Add(at("dir"), "md5", "", "true")
	f.Add(at("link"), "SHA1", "5", "")
	f.Add(at("nope"), "none", "", "true")
	f.Add(at("app.exe"), "", "4", "")
	f.Add("", "", "", "")
	f.Add("   ", "sha256", "abc", "yes")
	f.Add("victim.txt", "sha512", "-1", "1")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "99999999999999999999", "maybe")
	f.Add(at("a`b"), "`", "0", "`")
	f.Add(at(`a"b`), `"`, "1.5", "'")
	f.Add(at("a|b"), "|", "0x10", "&")
	f.Add(at("a\nb"), "md5\n", "\n", "\n")
	f.Add("-x", "-sha256", "-x", "-true")
	f.Add("..", "none", "1", "false")
	f.Add(`\\.\PhysicalDrive0`, "none", "1", "false")
	f.Add(at("CON"), "none", "1", "false")
	f.Add(at("a\x00b"), "md5", "1", "false")
	f.Fuzz(func(t *testing.T, path, checksum, maxSize, failIfMissing string) {
		for _, v := range []string{path, checksum, maxSize, failIfMissing} {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold NUL") // TestNUL covers it
			}
		}
		task.Out = io.Discard
		// follow and getSize take turns from the lengths, so the seeds reach them without a wider target.
		follow := map[bool]string{true: "true", false: ""}[len(path)%2 == 1]
		getSize := []string{"", "true", "false", "maybe"}[len(checksum)%4]
		for k, v := range map[string]string{"path": path, "checksum": checksum, "maxSize": maxSize, "failIfMissing": failIfMissing,
			"follow": follow, "getSize": getSize} {
			t.Setenv("INPUT_"+task.EnvName(k), v)
		}
		_, verr := readInputs()
		fk := newFake()
		r := &task.Run{}
		err := run(r, fk)
		if r.Changed {
			t.Fatal("a run counted as changed")
		}
		if verr != nil && (err == nil || len(fk.calls) > 0) {
			t.Fatalf("the inputs fail (%v), yet the run gave %v after calls %q", verr, err, fk.calls)
		}
	})
}
