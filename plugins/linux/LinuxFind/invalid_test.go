// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails with an error naming it, before any folder is read. LinuxFind changes nothing,
// so there are no calls to record; the result file would go to MZ_TEMP, which must stay empty.
func TestInvalid(t *testing.T) {
	base := map[string]string{"PATHS": "{dir}"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"paths missing", w("PATHS", ""), "paths is required"},
		{"paths spaces", w("PATHS", "   "), "paths is required"},
		{"paths only newlines", w("PATHS", "\n\n"), "paths is required"},
		{"paths relative", w("PATHS", "x"), "absolute path"},
		{"paths dot", w("PATHS", "."), "absolute path"},
		{"paths tilde", w("PATHS", "~/x"), "absolute path"},
		{"paths second relative", w("PATHS", "{dir}\nx"), "absolute path"},
		{"paths with a dot dot part", w("PATHS", "{dir}/a/.."), "without .. parts"},
		{"paths with a tab", w("PATHS", "{dir}\tx"), "one line"},
		{"paths with an escape", w("PATHS", "{dir}\x1b[31m"), "one line"},
		{"patterns bad glob", w("PATTERNS", "[a"), "input patterns"},
		{"patterns bad regex", w("PATTERNS", "(a", "USEREGEX", "true"), "input patterns"},
		{"patterns lookahead", w("PATTERNS", "a(?=b)", "USEREGEX", "true"), "input patterns"},
		{"excludes bad glob", w("EXCLUDES", "a[\n*.log"), "input excludes"},
		{"excludes bad regex", w("EXCLUDES", "*", "USEREGEX", "true"), "input excludes"},
		{"contains bad regex", w("CONTAINS", "(unclosed"), "input contains"},
		{"contains backreference", w("CONTAINS", `(a)\1`), "input contains"},
		{"useRegex yes", w("USEREGEX", "yes"), "input useRegex"},
		{"readWholeFile 1", w("READWHOLEFILE", "1"), "input readWholeFile"},
		{"fileType unknown", w("FILETYPE", "socket"), "input fileType"},
		{"fileType two", w("FILETYPE", "file,link"), "input fileType"},
		{"age words", w("AGE", "old"), "input age"},
		{"age bad unit", w("AGE", "5y"), "input age"},
		{"age two units", w("AGE", "5dd"), "input age"},
		{"age plus", w("AGE", "+5d"), "input age"},
		{"age double minus", w("AGE", "--5"), "input age"},
		{"age decimal", w("AGE", "1.5d"), "input age"},
		{"age space", w("AGE", "5 d"), "input age"},
		{"age huge", w("AGE", strings.Repeat("9", 25)), "input age"},
		{"age only unit", w("AGE", "d"), "input age"},
		{"ageStamp birth", w("AGESTAMP", "birth"), "input ageStamp"},
		{"size bad unit", w("SIZE", "5p"), "input size"},
		{"size words", w("SIZE", "big"), "input size"},
		{"size huge", w("SIZE", strings.Repeat("9", 25)+"t"), "input size"},
		{"size hex", w("SIZE", "0x10"), "input size"},
		{"recurse maybe", w("RECURSE", "maybe"), "input recurse"},
		{"depth abc", w("DEPTH", "abc"), "input depth"},
		{"depth 0", w("DEPTH", "0"), "input depth"},
		{"depth -1", w("DEPTH", "-1"), "input depth"},
		{"depth huge", w("DEPTH", strings.Repeat("9", 25)), "input depth"},
		{"hidden 0", w("HIDDEN", "0"), "input hidden"},
		{"follow on", w("FOLLOW", "on"), "input follow"},
		{"getChecksum sha1", w("GETCHECKSUM", "sha1"), "input getChecksum"},
		{"checksumAlgorithm crc32", w("CHECKSUMALGORITHM", "crc32"), "input checksumAlgorithm"},
		{"mode 8", w("MODE", "0648"), "input mode"},
		{"mode too big", w("MODE", "17777"), "input mode"},
		{"mode symbolic", w("MODE", "u=rw"), "input mode"},
		{"mode negative", w("MODE", "-644"), "input mode"},
		{"exactMode yes", w("EXACTMODE", "yes"), "input exactMode"},
		{"encoding cp1252", w("ENCODING", "cp1252"), "input encoding"},
		{"limit -1", w("LIMIT", "-1"), "input limit"},
		{"limit abc", w("LIMIT", "abc"), "input limit"},
		{"limit huge", w("LIMIT", strings.Repeat("9", 25)), "input limit"},
	}
	cases = append(cases, negtest.Inject("PATHS", base, "input paths")...)
	for _, in := range []string{"useRegex", "readWholeFile", "fileType", "age", "ageStamp", "size", "recurse", "depth",
		"hidden", "follow", "getChecksum", "checksumAlgorithm", "mode", "exactMode", "encoding", "limit"} {
		cases = append(cases, negtest.Inject(strings.ToUpper(in), base, "input "+in)...)
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		if err := os.WriteFile(filepath.Join(dir, "f"), []byte("a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		temp := filepath.Join(dir, "mztemp")
		if err := os.Mkdir(temp, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("MZ_TEMP", temp)
		return dir, func(bool) (bool, []string, error) {
			return false, nil, run()
		}
	})
}

// Names in patterns, excludes and contains are matched, never run: shell syntax is only text.
func TestInjectionIsText(t *testing.T) {
	dir := tree(t)
	for _, p := range negtest.Injections {
		if strings.ContainsAny(p[1], "\x00\n") {
			continue
		}
		for _, in := range []string{"PATTERNS", "EXCLUDES", "CONTAINS"} {
			setInputs(t, "PATHS", dir, in, p[1])
			task.Out = io.Discard
			o, err := readInputs()
			if err != nil {
				if in == "PATTERNS" || in == "EXCLUDES" { // "x'y" and friends are valid globs
					t.Errorf("%s %s: %v", in, p[0], err)
				}
				continue
			}
			find(o, time.Now())
		}
	}
}

// FuzzInputs: any inputs give success or an error, never a panic, a change, or an output after an error.
// Only paths that resolve inside the sandbox are searched, so the fuzzer never walks the host.
func FuzzInputs(f *testing.F) {
	f.Add("{dir}", "*.log", "", "", "", "", "", "", "", "", "")
	f.Add("{dir}", `a{1,3}\.log`, "b*", "true", "wor", "any", "5d", "-1k", "0644", "2", "1")
	f.Add("{dir}\n{dir}/nope", "", "", "", "(?s)a.b", "link", "-1w", "10", "600", "", "")
	f.Add("", "[a", "(", "yes", "(", "x", "+1", "1p", "999", "0", "-1")
	f.Add("x", "", "", "", "", "", "d", "5 d", "u=rw", "abc", strings.Repeat("9", 25))
	for _, p := range negtest.Injections {
		f.Add(p[1], p[1], p[1], p[1], p[1], p[1], p[1], p[1], p[1], p[1], p[1])
		f.Add("{dir}/"+p[1], p[1], p[1], "", p[1], "", "", "", "", "", "")
	}
	f.Fuzz(func(t *testing.T, paths, patterns, excludes, useRegex, contains, fileType, age, size, mode, depth, limit string) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a.log"), []byte("a\nb\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		os.Symlink(".", filepath.Join(dir, "loop")) // may fail on Windows
		temp := t.TempDir()
		t.Setenv("MZ_TEMP", temp)
		paths = strings.ReplaceAll(paths, "{dir}", dir)
		in := map[string]string{"PATHS": paths, "PATTERNS": patterns, "EXCLUDES": excludes, "USEREGEX": useRegex,
			"CONTAINS": contains, "FILETYPE": fileType, "AGE": age, "SIZE": size, "MODE": mode, "DEPTH": depth, "LIMIT": limit,
			"RECURSE": "true", "FOLLOW": "true", "HIDDEN": "true", "GETCHECKSUM": "true"}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte, so the agent cannot pass one
			}
			t.Setenv("INPUT_"+k, v)
		}
		task.Out = io.Discard
		if o, err := readInputs(); err == nil {
			for _, p := range o.paths {
				if rel, err := filepath.Rel(dir, p); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					return
				}
			}
		}
		before := negtest.Snapshot(t, dir)
		var out strings.Builder
		task.Out = &out
		err := run()
		if err != nil && strings.Contains(out.String(), "setvariable") {
			t.Fatalf("a failed run set outputs: %s", out.String())
		}
		if entries, _ := os.ReadDir(temp); err != nil && len(entries) != 0 {
			t.Fatal("a failed run wrote a result file")
		}
		if after := negtest.Snapshot(t, dir); after != before {
			t.Fatalf("the sandbox changed")
		}
	})
}
