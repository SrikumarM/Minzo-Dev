// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

var envNames = []string{"INPUT_MSG", "INPUT_VAR", "INPUT_VERBOSITY", "MZ_VAR_SYSTEM_DEBUG", "MZ_VAR_PLAY_VERBOSITY"}

// try runs the task with env (unset names are empty) and returns its stdout and error; no run may report a change.
func try(t *testing.T, env map[string]string, checkOnly bool) (string, error) {
	t.Helper()
	var out bytes.Buffer
	task.Out = &out
	for _, n := range envNames {
		t.Setenv(n, env[n])
	}
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	if r.Changed {
		t.Fatal("the run reported a change")
	}
	return out.String(), err
}

func TestDebug(t *testing.T) {
	t.Setenv("MZ_VAR_BUILD_BUILDNUMBER", "20261225.1")
	t.Setenv("MZ_VAR_CALC_SEMVER", "1.4.2")
	t.Setenv("MZ_SECRET_DEPLOYTOKEN", "s3cret")
	cases := []struct {
		name string
		env  map[string]string
		want string // the msg output, escaped; "" means nothing printed
	}{
		{"default", nil, "Hello world!"},
		{"message", map[string]string{"INPUT_MSG": "deploying web"}, "deploying web"},
		{"two lines", map[string]string{"INPUT_MSG": "a\r\nb"}, "a%0Ab"},
		{"command in message", map[string]string{"INPUT_MSG": "x\n##mz[task.complete result=Failed]"}, "x%0A##mz[task.complete result=Failed%5D"},
		{"variable", map[string]string{"INPUT_VAR": "Build.BuildNumber"}, "Build.BuildNumber: 20261225.1"},
		{"output variable", map[string]string{"INPUT_VAR": "calc.semver"}, "calc.semver: 1.4.2"},
		{"secret", map[string]string{"INPUT_VAR": "deployToken"}, "deployToken: ***"},
		{"not defined", map[string]string{"INPUT_VAR": "nope"}, "nope: (not defined)"},
		{"verbosity 0", map[string]string{"INPUT_MSG": "m", "INPUT_VERBOSITY": "0"}, "m"},
		{"verbosity above the run", map[string]string{"INPUT_MSG": "m", "INPUT_VERBOSITY": "1"}, ""},
		{"verbosity 2, run 1", map[string]string{"INPUT_MSG": "m", "INPUT_VERBOSITY": "2", "MZ_VAR_PLAY_VERBOSITY": "1"}, ""},
		{"verbosity 2, run 2", map[string]string{"INPUT_MSG": "m", "INPUT_VERBOSITY": "2", "MZ_VAR_PLAY_VERBOSITY": "2"}, "m"},
		{"verbosity 3, run 4", map[string]string{"INPUT_MSG": "m", "INPUT_VERBOSITY": "3", "MZ_VAR_PLAY_VERBOSITY": " 4 "}, "m"},
		{"System.Debug", map[string]string{"INPUT_MSG": "m", "INPUT_VERBOSITY": "9", "MZ_VAR_SYSTEM_DEBUG": "True"}, "m"},
		{"System.Debug false", map[string]string{"INPUT_MSG": "m", "INPUT_VERBOSITY": "1", "MZ_VAR_SYSTEM_DEBUG": "false"}, ""},
	}
	for _, c := range cases {
		for _, checkOnly := range []bool{false, true} {
			out, err := try(t, c.env, checkOnly)
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			line := "##mz[task.setvariable variable=msg;isOutput=true]" + c.want + "\n"
			if c.want == "" {
				if strings.Contains(out, "setvariable") || !strings.Contains(out, "Skipped") {
					t.Errorf("%s: printed although the verbosity is too low:\n%s", c.name, out)
				}
			} else if !strings.Contains(out, line) {
				t.Errorf("%s, checkOnly %v: no line %q:\n%s", c.name, checkOnly, line, out)
			}
			if strings.Contains(out, "s3cret") {
				t.Errorf("%s: the secret reached the log", c.name)
			}
			for _, l := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
				if strings.HasPrefix(l, "##") && !strings.HasPrefix(l, "##mz[task.setvariable variable=msg;") {
					t.Errorf("%s: line %q could pass for a command", c.name, l)
				}
			}
		}
	}
}

// A value too long for one logging command line is printed but not set as the output msg.
func TestLongValue(t *testing.T) {
	t.Setenv("MZ_VAR_BIG", strings.Repeat(";", 11<<10)) // 33 KiB once escaped
	out, err := try(t, map[string]string{"INPUT_VAR": "big"}, false)
	if err != nil || strings.Contains(out, "setvariable") || !strings.Contains(out, "output msg is not set") {
		t.Fatalf("err %v, log:\n%.300s", err, out)
	}
	out, err = try(t, map[string]string{"INPUT_MSG": strings.Repeat("a", 30<<10)}, false)
	if err != nil || !strings.Contains(out, "##mz[task.setvariable variable=msg;isOutput=true]aaa") {
		t.Fatalf("err %v, a 30 KiB message is not set: %.300s", err, out)
	}
}
