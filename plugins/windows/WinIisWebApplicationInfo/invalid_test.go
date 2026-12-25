// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: a bad input fails before IIS is read, so no list is made and no result file is written.
func TestInvalidInputs(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	cases := []checktest.Case{
		{"name root", map[string]string{"name": "/"}, "the input name"},
		{"name new line", map[string]string{"name": "api\nx"}, "the input name"},
		{"name dot dot", map[string]string{"name": "../api"}, "the input name"},
		{"name empty part", map[string]string{"name": "a//b"}, "the input name"},
		{"name backslash", map[string]string{"name": `a\b`}, "the input name"},
		{"name too long", map[string]string{"name": strings.Repeat("a", 261)}, "the input name"},
		{"site slash", map[string]string{"site": "a/b"}, "the input site"},
		{"site dots", map[string]string{"site": ".."}, "the input site"},
		{"site tab", map[string]string{"site": "a\tb"}, "the input site"},
		{"site too long", map[string]string{"site": strings.Repeat("s", 257)}, "the input site"},
		{"good name, bad site", map[string]string{"name": "api", "site": "a|b"}, "the input site"},
	}
	for _, p := range checktest.Injections {
		if p != "/x" { // a leading / is allowed in a path under the site
			cases = append(cases, checktest.Case{Name: "name " + p, Inputs: map[string]string{"name": p}, Want: "the input name"})
		}
		cases = append(cases, checktest.Case{Name: "site " + p, Inputs: map[string]string{"site": p}, Want: "the input site"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(f)
		var calls []string
		if f.lists > 0 {
			calls = append(calls, "IIS was read")
		}
		if left, _ := os.ReadDir(temp); len(left) > 0 {
			calls = append(calls, "a result file was written")
		}
		return calls, err
	})
}

// FuzzInputs: any inputs either list applications or fail before IIS is read; never a panic.
func FuzzInputs(f *testing.F) {
	for _, s := range [][2]string{{"api", "Default Web Site"}, {"", ""}, {"/shop/api/", "Shop"}, {"/", "a/b"},
		{"x';Write-Output INJECTED;'", "$(Write-Output INJECTED)"}, {"`", "-x"}, {"a\nb", "..."}, {"%COMSPEC%", "x|y"}} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, name, site string) {
		if strings.ContainsRune(name+site, 0) {
			t.Skip("an environment variable cannot hold NUL")
		}
		task.Out = io.Discard
		temp := t.TempDir()
		t.Setenv("MZ_TEMP", temp)
		t.Setenv("INPUT_NAME", name)
		t.Setenv("INPUT_SITE", site)
		fk := newFake()
		err := run(fk)
		left, _ := os.ReadDir(temp)
		if err != nil && (fk.lists > 0 || len(left) > 0) {
			t.Fatalf("failed with %v after reading IIS or writing a result", err)
		}
		if err == nil && len(left) != 1 {
			t.Fatalf("succeeded with %d result files", len(left))
		}
	})
}
