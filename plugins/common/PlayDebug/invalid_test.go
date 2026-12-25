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
	{"msg and var", map[string]string{"INPUT_MSG": "m", "INPUT_VAR": "x"}, "msg and var"},
	{"verbosity abc", map[string]string{"INPUT_VERBOSITY": "abc"}, "input verbosity"},
	{"verbosity -1", map[string]string{"INPUT_VERBOSITY": "-1"}, "input verbosity"},
	{"verbosity huge", map[string]string{"INPUT_VERBOSITY": "99999999999999999999999"}, "input verbosity"},
	{"verbosity 1.5", map[string]string{"INPUT_VERBOSITY": "1.5"}, "input verbosity"},
	{"verbosity injection", map[string]string{"INPUT_VERBOSITY": "1;echo INJECTED"}, "input verbosity"},
	{"var with a space", map[string]string{"INPUT_VAR": "a b"}, "input var"},
	{"var starts with a hyphen", map[string]string{"INPUT_VAR": "-x"}, "input var"},
	{"var starts with a dot", map[string]string{"INPUT_VAR": ".x"}, "input var"},
	{"var ends with a dot", map[string]string{"INPUT_VAR": "x."}, "input var"},
	{"var double dot", map[string]string{"INPUT_VAR": "a..b"}, "input var"},
	{"var a path", map[string]string{"INPUT_VAR": "../etc/passwd"}, "input var"},
	{"var a macro", map[string]string{"INPUT_VAR": "$(echo INJECTED)"}, "input var"},
	{"var semicolon", map[string]string{"INPUT_VAR": "x;echo INJECTED"}, "input var"},
	{"var backtick", map[string]string{"INPUT_VAR": "x`id`"}, "input var"},
	{"var quote", map[string]string{"INPUT_VAR": `x"y`}, "input var"},
	{"var pipe", map[string]string{"INPUT_VAR": "x|y"}, "input var"},
	{"var ampersand", map[string]string{"INPUT_VAR": "x&y"}, "input var"},
	{"var newline", map[string]string{"INPUT_VAR": "x\ny"}, "input var"},
	{"var non-ASCII", map[string]string{"INPUT_VAR": "wé"}, "input var"},
	{"var too long", map[string]string{"INPUT_VAR": strings.Repeat("a", 257)}, "input var"},
	{"Play.Verbosity abc", map[string]string{"INPUT_VERBOSITY": "1", "MZ_VAR_PLAY_VERBOSITY": "abc"}, "Play.Verbosity"},
	{"Play.Verbosity -2", map[string]string{"MZ_VAR_PLAY_VERBOSITY": "-2"}, "Play.Verbosity"},
}

// Every bad input fails before anything is printed or set.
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

// FuzzInputs: no panic, and a run either prints or fails having written nothing.
func FuzzInputs(f *testing.F) {
	f.Add("hello", "", "0", "")
	f.Add("", "Build.BuildNumber", "2", "3")
	for _, c := range invalidCases {
		f.Add(c.env["INPUT_MSG"], c.env["INPUT_VAR"], c.env["INPUT_VERBOSITY"], c.env["MZ_VAR_PLAY_VERBOSITY"])
	}
	f.Fuzz(func(t *testing.T, msg, name, verbosity, level string) {
		vals := []string{msg, name, verbosity, "", level}
		for i, n := range envNames {
			if os.Setenv(n, vals[i]) != nil {
				return // the environment cannot hold it (a NUL byte), so the agent cannot pass it
			}
			defer os.Unsetenv(n)
		}
		var out bytes.Buffer
		task.Out = &out
		r := &task.Run{}
		err := run(r)
		if r.Changed {
			t.Fatal("a change")
		}
		if err != nil && out.Len() != 0 {
			t.Fatalf("error %v after output %q", err, out.String())
		}
		for _, l := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
			if strings.HasPrefix(l, "##") && !strings.HasPrefix(l, "##mz[task.setvariable variable=msg;") {
				t.Fatalf("line %q could pass for a command", l)
			}
		}
	})
}
