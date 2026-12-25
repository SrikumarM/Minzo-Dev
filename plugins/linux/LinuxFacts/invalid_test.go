// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails with an error naming it, before any fact file runs or anything is written.
func TestInvalid(t *testing.T) {
	base := map[string]string{}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"gatherSubset unknown", w("GATHERSUBSET", "bogus"), "input gatherSubset"},
		{"gatherSubset only a bang", w("GATHERSUBSET", "!"), "input gatherSubset"},
		{"gatherSubset two bangs", w("GATHERSUBSET", "!!all"), "input gatherSubset"},
		{"gatherSubset upper case", w("GATHERSUBSET", "ALL"), "input gatherSubset"},
		{"gatherSubset lsb", w("GATHERSUBSET", "lsb"), "input gatherSubset"},
		{"gatherSubset good then bad", w("GATHERSUBSET", "all,nope"), "input gatherSubset"},
		{"gatherSubset glob", w("GATHERSUBSET", "*"), "input gatherSubset"},
		{"gatherTimeout abc", w("GATHERTIMEOUT", "abc"), "input gatherTimeout"},
		{"gatherTimeout -1", w("GATHERTIMEOUT", "-1"), "input gatherTimeout"},
		{"gatherTimeout 0", w("GATHERTIMEOUT", "0"), "input gatherTimeout"},
		{"gatherTimeout 3601", w("GATHERTIMEOUT", "3601"), "input gatherTimeout"},
		{"gatherTimeout 1.5", w("GATHERTIMEOUT", "1.5"), "input gatherTimeout"},
		{"gatherTimeout 10s", w("GATHERTIMEOUT", "10s"), "input gatherTimeout"},
		{"gatherTimeout yes", w("GATHERTIMEOUT", "yes"), "input gatherTimeout"},
		{"gatherTimeout huge", w("GATHERTIMEOUT", strings.Repeat("9", 25)), "input gatherTimeout"},
		{"filter open bracket", w("FILTER", "["), "input filter"},
		{"filter unclosed class", w("FILTER", "dist[ab"), "input filter"},
		{"filter trailing backslash", w("FILTER", `dist\`), "input filter"},
		{"filter with a tab", w("FILTER", "a\tb"), "input filter"},
		{"filter with an escape", w("FILTER", "a\x1b[31m"), "input filter"},
		{"factPath relative", w("FACTPATH", "facts.d"), "input factPath"},
		{"factPath dot slash", w("FACTPATH", "./facts.d"), "input factPath"},
		{"factPath dot dot", w("FACTPATH", ".."), "input factPath"},
		{"factPath tilde", w("FACTPATH", "~/facts"), "input factPath"},
		{"factPath dot dot part", w("FACTPATH", "/etc/../root"), "input factPath"},
		{"factPath ending in dot dot", w("FACTPATH", "/etc/.."), "input factPath"},
		{"factPath newline inside", w("FACTPATH", "/etc/x\n/root"), "input factPath"},
		{"factPath tab inside", w("FACTPATH", "/etc/x\ty"), "input factPath"},
		{"factPath DEL", w("FACTPATH", "/etc/x\x7f"), "input factPath"},
	}
	cases = append(cases, negtest.Inject("GATHERSUBSET", base, "input gatherSubset")...)
	cases = append(cases, negtest.Inject("GATHERTIMEOUT", base, "input gatherTimeout")...)
	cases = append(cases, negtest.Inject("FACTPATH", base, "input factPath")...)
	// filter patterns only ever reach path.Match, so shell syntax in one is a harmless pattern, not an error.
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		h, execs := fakeHost(t)
		t.Setenv("MZ_TEMP", dir)
		return dir, func(bool) (bool, []string, error) {
			err := run(h)
			return false, *execs, err
		}
	})
}

// FuzzInputs: any inputs give success or an error, never a panic; after an error nothing ran
// and no output was set. Fact files are read under the fixture root, so the host is never read.
func FuzzInputs(f *testing.F) {
	f.Add("", "", "", "")
	f.Add("all", "10", "distribution*", "/etc/minzo/facts.d")
	f.Add("!all,!min,local", "1", "local", "/etc/minzo/facts.d")
	f.Add("!hardware,ohai", "3600", "*", "/nope")
	f.Add("bogus", "0", "[", "rel")
	f.Add("!", "-1", `x\`, "/etc/../x")
	f.Add("all\nnetwork", strings.Repeat("9", 25), "a\tb", "/x\ny")
	for _, p := range negtest.Injections {
		f.Add(p[1], p[1], p[1], p[1])
		f.Add("all", "", p[1], "/"+p[1])
	}
	f.Fuzz(func(t *testing.T, subset, timeout, filter, factPath string) {
		in := map[string]string{"GATHERSUBSET": subset, "GATHERTIMEOUT": timeout, "FILTER": filter, "FACTPATH": factPath}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte, so the agent cannot pass one
			}
			t.Setenv("INPUT_"+k, v)
		}
		h, execs := fakeHost(t)
		t.Setenv("MZ_TEMP", t.TempDir())
		var out strings.Builder
		task.Out = &out
		err := run(h)
		task.Out = io.Discard
		if err != nil && (len(*execs) > 0 || strings.Contains(out.String(), "setvariable")) {
			t.Fatalf("a failed run ran %q or set outputs: %s", *execs, out.String())
		}
		if err == nil && !strings.Contains(out.String(), "variable=resultFile;") {
			t.Fatalf("a good run set no resultFile: %s", out.String())
		}
	})
}
