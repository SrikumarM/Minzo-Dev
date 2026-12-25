// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every bad input fails before anything of the machine is read, and writes no result file.
func TestInvalidInputs(t *testing.T) {
	temp, facts := t.TempDir(), t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	with := func(kv ...string) map[string]string {
		m := map[string]string{"gatherSubset": "all", "gatherTimeout": "10", "filter": "", "factPath": facts}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []checktest.Case{
		{"gatherSubset unknown", with("gatherSubset", "bogus"), "the input gatherSubset"},
		{"gatherSubset only a bang", with("gatherSubset", "!"), "the input gatherSubset"},
		{"gatherSubset two bangs", with("gatherSubset", "!!all"), "the input gatherSubset"},
		{"gatherSubset upper case", with("gatherSubset", "ALL"), "the input gatherSubset"},
		{"gatherSubset a Linux collector", with("gatherSubset", "selinux"), "the input gatherSubset"},
		{"gatherSubset good then bad", with("gatherSubset", "all,nope"), "the input gatherSubset"},
		{"gatherSubset glob", with("gatherSubset", "*"), "the input gatherSubset"},
		{"gatherTimeout abc", with("gatherTimeout", "abc"), "the input gatherTimeout"},
		{"gatherTimeout -1", with("gatherTimeout", "-1"), "the input gatherTimeout"},
		{"gatherTimeout 0", with("gatherTimeout", "0"), "the input gatherTimeout"},
		{"gatherTimeout 3601", with("gatherTimeout", "3601"), "the input gatherTimeout"},
		{"gatherTimeout 1.5", with("gatherTimeout", "1.5"), "the input gatherTimeout"},
		{"gatherTimeout 10s", with("gatherTimeout", "10s"), "the input gatherTimeout"},
		{"gatherTimeout yes", with("gatherTimeout", "yes"), "the input gatherTimeout"},
		{"gatherTimeout huge", with("gatherTimeout", strings.Repeat("9", 25)), "the input gatherTimeout"},
		{"filter open bracket", with("filter", "["), "the input filter"},
		{"filter unclosed class", with("filter", "dist[ab"), "the input filter"},
		{"filter trailing backslash", with("filter", `dist\`), "the input filter"},
		{"filter tab", with("filter", "a\tb"), "the input filter"},
		{"filter escape", with("filter", "a\x1b[31m"), "the input filter"},
		{"factPath relative", with("factPath", "facts.d"), "the input factPath"},
		{"factPath dot dot", with("factPath", ".."), "the input factPath"},
		{"factPath dot dot part", with("factPath", facts+string(os.PathSeparator)+".."+string(os.PathSeparator)+"x"), "the input factPath"},
		{"factPath newline", with("factPath", facts+"\n"+facts), "the input factPath"},
		{"factPath tab", with("factPath", facts+"\tx"), "the input factPath"},
		{"factPath device", with("factPath", facts+string(os.PathSeparator)+"NUL"), "the input factPath"},
		{"factPath device path", with("factPath", `\\.\PhysicalDrive0`), "the input factPath"},
		{"factPath wildcard", with("factPath", facts+string(os.PathSeparator)+"*"), "the input factPath"},
		{"factPath tilde", with("factPath", "~/facts"), "the input factPath"},
		{"bad subset and timeout", with("gatherSubset", "x", "gatherTimeout", "x"), "the input gatherSubset"},
	}
	if runtime.GOOS == "windows" {
		cases = append(cases,
			checktest.Case{Name: "factPath drive relative", Inputs: with("factPath", `C:facts`), Want: "the input factPath"},
			checktest.Case{Name: "factPath rooted without a drive", Inputs: with("factPath", `\facts`), Want: "the input factPath"})
	}
	for _, p := range checktest.Injections {
		cases = append(cases,
			checktest.Case{Name: "gatherSubset injection " + p, Inputs: with("gatherSubset", p), Want: "the input gatherSubset"},
			checktest.Case{Name: "gatherTimeout injection " + p, Inputs: with("gatherTimeout", p), Want: "the input gatherTimeout"})
		if p != "/x" || runtime.GOOS == "windows" { // /x is an absolute path everywhere but Windows
			cases = append(cases, checktest.Case{Name: "factPath injection " + p, Inputs: with("factPath", p), Want: "the input factPath"})
		}
	}
	// filter patterns only ever reach path.Match, so shell syntax in one is a harmless pattern, not an error.
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(f)
		var calls []string
		if f.calls > 0 {
			calls = append(calls, "the machine was read")
		}
		if left, _ := os.ReadDir(temp); len(left) > 0 {
			calls = append(calls, "a result file was written")
		}
		return calls, err
	})
}

// FuzzInputs: any inputs succeed or fail, never panic, and a failed input check means nothing was read.
func FuzzInputs(f *testing.F) {
	dir := f.TempDir()
	f.Add("", "", "", dir)
	f.Add("all", "10", "distribution*", dir)
	f.Add("!all,!min,local", "1", "local", dir)
	f.Add("!hardware,ohai", "3600", "*", dir+"/missing")
	f.Add("bogus", "0", "[", "rel")
	f.Add("!", "-1", `x\`, dir+"/../x")
	f.Add("all\nnetwork", strings.Repeat("9", 25), "a\tb", "/x\ny")
	for _, p := range checktest.Injections {
		f.Add(p, p, p, p)
		f.Add("all", "", p, dir+"/"+p)
	}
	f.Fuzz(func(t *testing.T, subset, timeout, filter, factPath string) {
		in := map[string]string{"GATHERSUBSET": subset, "GATHERTIMEOUT": timeout, "FILTER": filter, "FACTPATH": factPath}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold NUL")
			}
			t.Setenv("INPUT_"+k, v)
		}
		task.Out = io.Discard
		t.Setenv("MZ_TEMP", t.TempDir())
		_, verr := readInputs()
		fk := newFake()
		err := run(fk)
		if verr != nil && (err == nil || fk.calls > 0) {
			t.Fatalf("the inputs fail (%v), yet the run gave %v after %d reads", verr, err, fk.calls)
		}
		if verr == nil && err != nil {
			t.Fatalf("valid inputs, yet the run failed: %v", err)
		}
	})
}
