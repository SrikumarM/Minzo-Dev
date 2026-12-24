// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: the fake has git installed and could change anything, so every case would make
// a changing call if its inputs got through. No case may read or run choco at all.
func TestInvalidInputs(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "feed.txt")
	os.WriteFile(file, nil, 0o644)
	sep := string(os.PathSeparator)
	with := func(kv ...string) map[string]string {
		m := map[string]string{"names": "git=2.43.0\nvim"}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []checktest.Case{
		{"names missing", map[string]string{"state": "present"}, "names is required"},
		{"names empty", with("names", ""), "names is required"},
		{"names spaces", with("names", "   "), "names is required"},
		{"names newline only", with("names", "\n"), "names is required"},
		{"names blank lines and commas", with("names", "\r\n , \r\n,"), "names is required"},
		{"names an option", with("names", "-y"), "the input names"},
		{"names a long option", with("names", "git\n--force"), "the input names"},
		{"names starts with a dot", with("names", ".hidden"), "the input names"},
		{"names with a space", with("names", "git vim"), "the input names"},
		{"names with a semicolon", with("names", "x;echo INJECTED"), "the input names"},
		{"names with a subshell", with("names", "$(echo INJECTED)"), "the input names"},
		{"names with a backtick", with("names", "git`"), "the input names"},
		{"names with a quote", with("names", `git"`), "the input names"},
		{"names with a single quote", with("names", "git'"), "the input names"},
		{"names with a pipe", with("names", "git|calc"), "the input names"},
		{"names with an ampersand", with("names", "git&echo INJECTED"), "the input names"},
		{"names with a tab", with("names", "git\tvim"), "the input names"},
		{"names a path", with("names", `..\git`), "the input names"},
		{"names a nupkg file", with("names", `C:\pkgs\git.nupkg`), "the input names"},
		{"names too long", with("names", strings.Repeat("a", 101)), "the input names"},
		{"names twice", with("names", "git\nGIT"), "the package GIT twice"},
		{"version empty", with("names", "git="), "the input names"},
		{"version spaces", with("names", "git=  "), "the input names"},
		{"version twice", with("names", "git==1.0"), "the input names"},
		{"version with two signs", with("names", "git=1.0=2.0"), "the input names"},
		{"version a word", with("names", "git=abc"), "the input names"},
		{"version negative", with("names", "git=-1"), "the input names"},
		{"version an option", with("names", "git=--force"), "the input names"},
		{"version five parts", with("names", "git=1.2.3.4.5"), "the input names"},
		{"version huge", with("names", "git=99999999999999999999"), "the input names"},
		{"version a range", with("names", "git=[1.0,2.0)"), "the input names"},
		{"version with a semicolon", with("names", "git=1.0;echo INJECTED"), "the input names"},
		{"version with a subshell", with("names", "git=$(echo INJECTED)"), "the input names"},
		{"version with a space", with("names", "git=1.0 --force"), "the input names"},
		{"id empty before a version", with("names", "=1.0"), "the input names"},
		{"state unknown", with("state", "installed"), "the input state"},
		{"state a number", with("state", "1"), "the input state"},
		{"state with a payload", with("state", "present;echo INJECTED"), "the input state"},
		{"state with a new line", with("state", "present\nabsent"), "the input state"},
		{"pin yes", with("pin", "yes"), "the input pin"},
		{"pin one", with("pin", "1"), "the input pin"},
		{"pin an option", with("pin", "-1"), "the input pin"},
		{"version with latest", with("state", "latest"), "only state present uses"},
		{"version with absent", with("state", "absent"), "only state present uses"},
		{"pin true with absent", with("names", "git", "state", "absent", "pin", "true"), "the input pin"},
		{"pin false with absent", with("names", "git", "state", "absent", "pin", "false"), "the input pin"},
		{"remove chocolatey itself", with("names", "git\nChocolatey", "state", "absent"), "the input names holds chocolatey"},
		{"source http", with("source", "http://feed.example.test/"), "the input source"},
		{"source ftp", with("source", "ftp://feed.example.test/"), "the input source"},
		{"source file URL", with("source", "file:///C:/pkgs"), "the input source"},
		{"source without a host", with("source", "https:///api/v2"), "the input source"},
		{"source with a password", with("source", "https://user:secret@feed.example.test/"), "the input source"},
		{"source with a token in the query", with("source", "https://feed.example.test/?token=secret"), "the input source"},
		{"source with a fragment", with("source", "https://feed.example.test/#x"), "the input source"},
		{"source two feeds", with("source", "https://a.example.test/;https://b.example.test/"), "the input source"},
		{"source with a space", with("source", "https://feed.example.test/a b"), "the input source"},
		{"source with a quote", with("source", `https://feed.example.test/a"b`), "the input source"},
		{"source with a new line", with("source", "https://feed.example.test/\n--force"), "the input source"},
		{"source broken URL", with("source", "https://[::1"), "the input source"},
		{"source relative", with("source", `pkgs`), "the input source"},
		{"source dot dot", with("source", `..\pkgs`), "the input source"},
		{"source dot segments", with("source", dir+sep+"x"+sep+".."+sep+"y"), "the input source"},
		{"source a device path", with("source", `\\.\pipe\feed`), "the input source"},
		{"source a device name", with("source", dir+sep+"NUL"), "the input source"},
		{"source a root", with("source", filepath.VolumeName(dir)+sep), "a drive root"},
		{"source a missing folder", with("source", dir+sep+"none"), "not a folder"},
		{"source a file", with("source", file), "not a folder"},
		{"source an option", with("source", "--force"), "the input source"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases,
			checktest.Case{Name: "names " + p, Inputs: with("names", "git\n"+p), Want: "the input names"},
			checktest.Case{Name: "version " + p, Inputs: with("names", "git="+p), Want: "the input names"},
			checktest.Case{Name: "state " + p, Inputs: with("state", p), Want: "the input state"},
			checktest.Case{Name: "pin " + p, Inputs: with("pin", p), Want: "the input pin"},
			checktest.Case{Name: "source " + p, Inputs: with("source", p), Want: "the input source"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		f.installed["git"] = "2.40.0"
		f.latest["git"] = "2.43.0"
		err := run(r, f)
		return append(f.reads, f.calls...), err
	})
}

// A NUL cannot reach an environment variable, so these go to parse directly.
func TestInvalidNUL(t *testing.T) {
	for _, in := range [][4]string{
		{"git\x00vim", "", "", ""},
		{"git=1.0\x00", "", "", ""},
		{"git", "present\x00", "", ""},
		{"git", "", "https://feed.example.test/\x00", ""},
		{"git", "", "", "true\x00"},
	} {
		if _, err := parse(in[0], in[1], in[2], in[3]); err == nil || !strings.Contains(err.Error(), "the input") {
			t.Errorf("%q: %v", in, err)
		}
	}
}
