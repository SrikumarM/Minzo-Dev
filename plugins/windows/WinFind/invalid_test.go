// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every bad input fails before WinFind reads anything, so the fake records no call at all,
// and no result file is written to MZ_TEMP.
func TestInvalidInputs(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	with := func(kv ...string) map[string]string {
		m := map[string]string{"paths": root, "patterns": "*.log", "recurse": "true"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	sep := string(os.PathSeparator)
	cases := []checktest.Case{
		{"paths missing", map[string]string{}, "paths is required"},
		{"paths empty", with("paths", ""), "paths is required"},
		{"paths spaces", with("paths", "   "), "paths is required"},
		{"paths newlines only", with("paths", "\n\r\n\n"), "paths is required"},
		{"paths relative", with("paths", "logs"), "the input paths"},
		{"paths relative with a leading dash", with("paths", "-logs"), "the input paths"},
		{"paths one good one relative", with("paths", root+"\nlogs"), "the input paths"},
		{"paths injection", with("paths", "x;echo INJECTED"), "the input paths"},
		{"paths subshell", with("paths", "$(echo INJECTED)"), "the input paths"},
		{"paths backtick", with("paths", "`x`"), "the input paths"},
		{"paths ampersand", with("paths", "x&echo INJECTED"), "the input paths"},
		{"paths dot dot", with("paths", ".."), "the input paths"},
		{"paths dot dot segment", with("paths", root+sep+".."+sep+"x"), "the input paths"},
		{"paths device", with("paths", root+sep+"CON"), "the input paths"},
		{"paths device path", with("paths", `\\.\PhysicalDrive0`), "the input paths"},
		{"paths long prefix", with("paths", `\\?\C:\`), "the input paths"},
		{"paths wildcard", with("paths", root+sep+"*"), "the input paths"},
		{"paths pipe", with("paths", root+sep+"a|b"), "the input paths"},
		{"paths quote", with("paths", root+sep+`a"b`), "the input paths"},
		{"paths tab", with("paths", root+sep+"a\tb"), "the input paths"},
		{"patterns tab", with("patterns", "a\tb"), "the input patterns"},
		{"patterns unclosed set", with("patterns", "[a"), "the input patterns"},
		{"patterns trailing backslash", with("patterns", `a\`), "the input patterns"},
		{"patterns bad regex", with("patterns", "(a", "useRegex", "true"), "the input patterns"},
		{"patterns lookahead", with("patterns", "(?=a)", "useRegex", "true"), "the input patterns"},
		{"patterns bad repeat", with("patterns", "a{1001}", "useRegex", "true"), "the input patterns"},
		{"excludes unclosed set", with("excludes", "[x"), "the input excludes"},
		{"excludes bad regex", with("patterns", "", "excludes", "*", "useRegex", "true"), "the input excludes"},
		{"useRegex yes", with("useRegex", "yes"), "the input useRegex"},
		{"caseSensitive 1", with("caseSensitive", "1"), "the input caseSensitive"},
		{"fileType unknown", with("fileType", "files"), "the input fileType"},
		{"fileType injection", with("fileType", "file;echo INJECTED"), "the input fileType"},
		{"fileType leading dash", with("fileType", "-file"), "the input fileType"},
		{"fileType two", with("fileType", "file,directory"), "the input fileType"},
		{"age letters", with("age", "abc"), "the input age"},
		{"age unknown unit", with("age", "5y"), "the input age"},
		{"age two units", with("age", "5dd"), "the input age"},
		{"age decimal", with("age", "1.5d"), "the input age"},
		{"age plus", with("age", "+5d"), "the input age"},
		{"age space inside", with("age", "5 d"), "the input age"},
		{"age double minus", with("age", "--5"), "the input age"},
		{"age huge", with("age", "99999999999999999999"), "the input age"},
		{"age huge in weeks", with("age", "99999999999w"), "the input age"},
		{"age injection", with("age", "5d;echo INJECTED"), "the input age"},
		{"ageStamp unknown", with("ageStamp", "birth"), "the input ageStamp"},
		{"size letters", with("size", "big"), "the input size"},
		{"size unknown unit", with("size", "5p"), "the input size"},
		{"size kb", with("size", "5kb"), "the input size"},
		{"size huge", with("size", "9999999999999999999"), "the input size"},
		{"size huge in TiB", with("size", "9999999t"), "the input size"},
		{"size newline", with("size", "5\n6"), "the input size"},
		{"recurse yes", with("recurse", "yes"), "the input recurse"},
		{"hidden 1", with("hidden", "1"), "the input hidden"},
		{"follow injection", with("follow", "true;echo INJECTED"), "the input follow"},
		{"getChecksum no", with("getChecksum", "no"), "the input getChecksum"},
		{"checksumAlgorithm unknown", with("checksumAlgorithm", "crc32"), "the input checksumAlgorithm"},
		{"checksumAlgorithm sha224 not offered", with("checksumAlgorithm", "sha224"), "the input checksumAlgorithm"},
		{"checksumAlgorithm spelled out", with("checksumAlgorithm", "SHA-256"), "the input checksumAlgorithm"},
		{"depth letters", with("depth", "abc"), "the input depth"},
		{"depth zero", with("depth", "0"), "the input depth"},
		{"depth negative", with("depth", "-1"), "the input depth"},
		{"depth huge", with("depth", "99999999999999999999"), "the input depth"},
		{"depth without recurse", with("depth", "2", "recurse", "false"), "the input depth needs recurse"},
		{"depth without recurse set", with("depth", "2", "recurse", ""), "the input depth needs recurse"},
		// The first bad input is named.
		{"bad paths and patterns", with("paths", "rel", "patterns", "[a"), "the input paths"},
	}
	if runtime.GOOS == "windows" {
		cases = append(cases,
			checktest.Case{Name: "paths drive relative", Inputs: with("paths", `C:logs`), Want: "the input paths"},
			checktest.Case{Name: "paths rooted without a drive", Inputs: with("paths", `\logs`), Want: "the input paths"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(f)
		if left, _ := os.ReadDir(temp); len(left) > 0 {
			f.calls = append(f.calls, "a result file was written")
		}
		return f.calls, err
	})
}

// TestNUL: an environment variable cannot hold NUL, so the agent never passes one; the checks refuse it anyway.
func TestNUL(t *testing.T) {
	if err := check.Path("paths", root+"\x00"); err == nil {
		t.Error("NUL in a path")
	}
	if err := check.Line("patterns", "a\x00"); err == nil {
		t.Error("NUL in a pattern")
	}
}

// FuzzInputs: any inputs either succeed or fail and never count as changed; a failing input check means no read at all.
func FuzzInputs(f *testing.F) {
	f.Add(root, "*.log", "", "false", "file", "5d", "1k", "true", "2", "false")
	f.Add(root+"\n"+at("sub"), `^\d{1,3}$`, "x*", "true", "any", "-2h", "-10", "true", "", "true")
	f.Add(at("gone"), "", "", "", "", "", "", "", "", "")
	f.Add("", "", "", "", "", "", "", "", "", "")
	f.Add("logs", "[a", "(a", "yes", "files", "5y", "5kb", "1", "0", "1")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "`", "true", "-file", "99999999999w", "9999999t", "true", "-1", "true")
	f.Add(`\\.\PhysicalDrive0`, `a\`, "|", "false", "link", "--5", "+5", "false", "2", "false")
	f.Add(root+"\x00", "a\tb", "&", "", "directory", "1.5d", "5 k", "", "99999999999999999999", "")
	f.Fuzz(func(t *testing.T, paths, patterns, excludes, useRegex, fileType, age, size, recurse, depth, follow string) {
		in := map[string]string{"paths": paths, "patterns": patterns, "excludes": excludes, "useRegex": useRegex, "fileType": fileType,
			"age": age, "size": size, "recurse": recurse, "depth": depth, "follow": follow}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold NUL") // TestNUL covers it
			}
		}
		task.Out = io.Discard
		t.Setenv("MZ_TEMP", t.TempDir())
		for _, k := range inputNames {
			t.Setenv("INPUT_"+task.EnvName(k), in[k])
		}
		_, verr := readInputs()
		fk := newFake()
		err := run(fk)
		if verr != nil && (err == nil || len(fk.calls) > 0) {
			t.Fatalf("the inputs fail (%v), yet the run gave %v after calls %q", verr, err, fk.calls)
		}
		if verr == nil && err != nil {
			t.Fatalf("valid inputs, yet the run failed: %v", err)
		}
	})
}
