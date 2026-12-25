// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

var invalidCases = []struct {
	name string
	env  map[string]string
	want string // part of the error
}{
	{"that missing", nil, "input that"},
	{"that whitespace", map[string]string{"INPUT_THAT": "  \t "}, "input that"},
	{"that newlines", map[string]string{"INPUT_THAT": "\n\r\n\n"}, "input that"},
	{"variable tag", map[string]string{"INPUT_THAT": "{{ 7 * 7 }}"}, "input that, line 1"},
	{"close and reopen", map[string]string{"INPUT_THAT": "1 == 1\nx) %}INJECTED{% if (1"}, "input that, line 2"},
	{"block start", map[string]string{"INPUT_THAT": "{% raw"}, "input that, line 1"},
	{"close only", map[string]string{"INPUT_THAT": "1 }}"}, "input that, line 1"},
	{"comment", map[string]string{"INPUT_THAT": "1 == 1 {# note #}"}, "input that, line 1"},
	{"comment end", map[string]string{"INPUT_THAT": "1 #}"}, "input that, line 1"},
	{"delimiter in a string", map[string]string{"INPUT_THAT": "'{{' != ''"}, "input that, line 1"},
	{"nested dict literal", map[string]string{"INPUT_THAT": "{'a': {'b': 1}} != {}"}, "input that, line 1"},
	// a bad later line is refused before any condition runs
	{"delimiter after a false line", map[string]string{"INPUT_THAT": "1 == 2\n{{ x }}"}, "input that, line 2"},
	{"quiet yes", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_QUIET": "yes"}, "quiet"},
	{"quiet injection", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_QUIET": "true;echo INJECTED"}, "quiet"},
	{"variables a list", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": "- a\n- b"}, "input variables"},
	{"variables a scalar", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": "x;echo INJECTED"}, "input variables"},
	{"variables bad yaml", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": "a: [1, 2"}, "input variables"},
	{"variables bad json", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": `{"a": 1,`}, "input variables"},
	{"variables duplicate key", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": "a: 1\na: 2"}, "input variables"},
	{"variables anchor", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": "a: &x 1\nb: *x"}, "input variables"},
	{"variables key vars", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": "vars: {}"}, "input variables cannot set vars"},
	{"variables key hyphen", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": "a-b: 1"}, "input variables"},
	{"variables key leading hyphen", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": "-x: 1"}, "input variables"},
	{"variables key digit", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": "1a: 1"}, "input variables"},
	{"variables key empty", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": `{"": 1}`}, "input variables"},
	{"variables key macro", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": `{"$(echo INJECTED)": 1}`}, "input variables"},
	{"variables key semicolon", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": `{"x;echo INJECTED": 1}`}, "input variables"},
	{"variables key backtick", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": "{\"x`id`\": 1}"}, "input variables"},
	{"variables key quote", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": `{"x\"y": 1}`}, "input variables"},
	{"variables key pipe", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": `{"x|y": 1}`}, "input variables"},
	{"variables key ampersand", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": `{"x&y": 1}`}, "input variables"},
	{"variables key newline", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": `{"x\ny": 1}`}, "input variables"},
	{"variables key path", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": `{"../etc/passwd": 1}`}, "input variables"},
	{"variables key too long", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": strings.Repeat("a", 101) + ": 1"}, "input variables"},
	{"variables not UTF-8", map[string]string{"INPUT_THAT": "1 == 1", "INPUT_VARIABLES": "a: \xff"}, "input variables"},
}

// Every bad input fails before any condition runs, so nothing is logged or set.
func TestInvalid(t *testing.T) {
	for _, c := range invalidCases {
		for _, checkOnly := range []bool{false, true} {
			out, err := try(t, c.env, checkOnly)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s: err = %v, want one naming %q", c.name, err, c.want)
			}
			if out != "" {
				t.Errorf("%s: a failed run wrote %q", c.name, out)
			}
		}
	}
}

// FuzzInputs: no panic, no change, and a run either passes (passed=true) or fails having never logged success.
func FuzzInputs(f *testing.F) {
	f.Add("vars.N == '5'\nport > 1", "port: 8080", "", "false")
	f.Add("1 == 2", "", "custom", "true")
	f.Add("x is defined and x in [1, 2]", `{"x": 2}`, "", "")
	for _, c := range invalidCases {
		f.Add(c.env["INPUT_THAT"], c.env["INPUT_VARIABLES"], c.env["INPUT_FAILMSG"], c.env["INPUT_QUIET"])
	}
	f.Fuzz(func(t *testing.T, that, variables, failMsg, quiet string) {
		vals := []string{that, failMsg, "", quiet, variables}
		for i, n := range envNames {
			if os.Setenv(n, vals[i]) != nil {
				return // the environment cannot hold it (a NUL byte), so the agent cannot pass it
			}
			defer os.Unsetenv(n)
		}
		os.Setenv("MZ_VAR_N", "5")
		defer os.Unsetenv("MZ_VAR_N")
		var out bytes.Buffer
		task.Out = &out
		r := &task.Run{}
		err := run(r)
		if r.Changed {
			t.Fatal("a change")
		}
		passed := strings.Contains(out.String(), output("passed", "true"))
		if (err == nil) != passed {
			t.Fatalf("err = %v but passed output: %v\n%s", err, passed, out.String())
		}
		if err != nil && strings.Contains("\n"+out.String(), "\nAll assertions passed\n") {
			t.Fatalf("a failed run logged success:\n%s", out.String())
		}
	})
}
