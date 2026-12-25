// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/yamlite"
)

var envNames = []string{"INPUT_THAT", "INPUT_FAILMSG", "INPUT_SUCCESSMSG", "INPUT_QUIET", "INPUT_VARIABLES"}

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

func output(name, value string) string {
	return "##mz[task.setvariable variable=" + name + ";isOutput=true]" + value + "\n"
}

func jobEnv(t *testing.T) {
	t.Setenv("MZ_VAR_BUILD_SOURCEBRANCHNAME", "main")
	t.Setenv("MZ_VAR_N", "5")
	t.Setenv("MZ_VAR_EMPTY", "")
	t.Setenv("MZ_SECRET_DEPLOYTOKEN", "s3cret")
	t.Setenv("MZ_VAR_TOKENCOPY", "s3cret")
}

func TestPass(t *testing.T) {
	jobEnv(t)
	for _, that := range []string{
		"1 == 1",
		"vars.BUILD_SOURCEBRANCHNAME == 'main'",
		"true and not false\nfalse or 1 < 2",
		"'a' in ['a', 'b']\n'ai' in vars.BUILD_SOURCEBRANCHNAME\n'x' not in vars.BUILD_SOURCEBRANCHNAME",
		"nope is not defined\nvars.NOPE is undefined\nvars.BUILD_SOURCEBRANCHNAME is defined",
		"vars.N == '5'\nnot (vars.N == 5)\nvars.N | int == 5\nvars.EMPTY == ''",
		"vars.DEPLOYTOKEN is undefined\nvars.TOKENCOPY is undefined",
		"\r\n  1 < 2  \r\n\r\n2 < 3\r\n",
		"{'a': 1}.a == 1",
	} {
		for _, checkOnly := range []bool{false, true} {
			out, err := try(t, map[string]string{"INPUT_THAT": that}, checkOnly)
			if err != nil {
				t.Fatalf("%q: %v", that, err)
			}
			for _, want := range []string{output("passed", "true"), output("failedCondition", ""), "All assertions passed\n"} {
				if !strings.Contains(out, want) {
					t.Errorf("%q: the log has no %q:\n%s", that, want, out)
				}
			}
			if strings.Contains(out, "s3cret") {
				t.Errorf("%q: a secret value reached the log:\n%s", that, out)
			}
		}
	}
}

func TestVariables(t *testing.T) {
	jobEnv(t)
	for _, c := range []struct{ vars, that string }{
		{"port: 8080\nname: web", "port > 1024\nport != '8080'\nname == 'web'\nvars.N == '5'"},
		{`{"n": 3, "list": [1, 2], "d": {"k": true}}`, "n == 3 and 2 in list\nd.k\nlist | length == 2"},
		{"ratio: 1.5\nnothing: null\nflag: false", "ratio > 1\nnothing is none\nnot flag"},
	} {
		out, err := try(t, map[string]string{"INPUT_THAT": c.that, "INPUT_VARIABLES": c.vars}, false)
		if err != nil || !strings.Contains(out, output("passed", "true")) {
			t.Errorf("%q: err = %v\n%s", c.that, err, out)
		}
	}
}

func TestFalse(t *testing.T) {
	jobEnv(t)
	cases := []struct {
		name, that, failMsg, wantErr, wantCond string
	}{
		{"plain", "1 == 2", "", "Assertion failed: 1 == 2", "1 == 2"},
		{"string vs number", "vars.N == 5", "", "Assertion failed: vars.N == 5", "vars.N == 5"},
		// the first false line stops the check: the undefined name on line 4 is never evaluated
		{"mixed", "1 == 1\n\n  2 > 3  \nnope", "", "Assertion failed: 2 > 3", "2 > 3"},
		{"failMsg", "vars.BUILD_SOURCEBRANCHNAME == 'release'", "deploy only from release", "deploy only from release", "vars.BUILD_SOURCEBRANCHNAME == 'release'"},
		{"empty string", "vars.EMPTY", "", "Assertion failed: vars.EMPTY", "vars.EMPTY"},
	}
	for _, c := range cases {
		for _, checkOnly := range []bool{false, true} {
			out, err := try(t, map[string]string{"INPUT_THAT": c.that, "INPUT_FAILMSG": c.failMsg}, checkOnly)
			if err == nil || err.Error() != c.wantErr {
				t.Fatalf("%s: err = %v, want %q", c.name, err, c.wantErr)
			}
			for _, want := range []string{output("passed", "false"), output("failedCondition", c.wantCond), "Failed (line "} {
				if !strings.Contains(out, want) {
					t.Errorf("%s: the log has no %q:\n%s", c.name, want, out)
				}
			}
			if strings.Contains(out, "All assertions passed") {
				t.Errorf("%s: logged success:\n%s", c.name, out)
			}
		}
	}
}

func TestErrors(t *testing.T) {
	jobEnv(t)
	cases := []struct{ name, that, want string }{
		{"undefined name", "1 == 1\n\nnope > 1", "the input that, line 3 (nope > 1): 'nope' is undefined"},
		{"undefined key", "vars.NOPE == 'x'", "the input that, line 1 (vars.NOPE == 'x'): 'dict object' has no attribute"},
		{"syntax", "\n\n1 ==", "the input that, line 3 (1 ==)"},
		{"unclosed string", "'abc", "the input that, line 1"},
		{"inline if without else", "1 if false", "the input that, line 1 (1 if false): the inline if expression"},
		{"order string and number", "vars.N > 3", "the input that, line 1 (vars.N > 3): cannot order"},
		{"unknown filter", "1 | nofilter", "the input that, line 1 (1 | nofilter): unknown filter"},
		{"shell text", "x;echo INJECTED", "the input that, line 1"},
		{"command substitution", "$(echo INJECTED)", "the input that, line 1"},
		{"backtick", "x`id`", "the input that, line 1"},
		{"hyphen", "-x", "the input that, line 1 (-x): 'x' is undefined"},
	}
	for _, c := range cases {
		for _, checkOnly := range []bool{false, true} {
			out, err := try(t, map[string]string{"INPUT_THAT": c.that, "INPUT_FAILMSG": "custom"}, checkOnly)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("%s: err = %v, want one with %q", c.name, err, c.want)
			}
			if !strings.Contains(out, output("passed", "false")) {
				t.Errorf("%s: passed was not set to false:\n%s", c.name, out)
			}
		}
	}
}

func TestQuietAndMessages(t *testing.T) {
	out, err := try(t, map[string]string{"INPUT_THAT": "1 == 1\n2 == 2", "INPUT_SUCCESSMSG": "ready to ship"}, false)
	if err != nil || !strings.Contains(out, "Passed: 2 == 2\n") || !strings.Contains(out, "ready to ship\n") {
		t.Errorf("err = %v\n%s", err, out)
	}
	out, err = try(t, map[string]string{"INPUT_THAT": "1 == 1\n2 == 2", "INPUT_QUIET": "true"}, false)
	if err != nil || strings.Contains(out, "Passed") || strings.Contains(out, "assertions passed") {
		t.Errorf("quiet pass: err = %v\n%s", err, out)
	}
	out, err = try(t, map[string]string{"INPUT_THAT": "1 == 1\n2 == 3", "INPUT_QUIET": "true"}, false)
	if err == nil || strings.Contains(out, "Passed") || !strings.Contains(out, "Failed (line 2): 2 == 3\n") {
		t.Errorf("quiet fail: err = %v\n%s", err, out)
	}
	// a condition cannot write a logging command into the log
	out, _ = try(t, map[string]string{"INPUT_THAT": "'##mz[task.complete result=Failed]' != ''"}, false)
	if strings.Contains(out, "\n##mz[task.complete") || strings.HasPrefix(out, "##mz[task.complete") {
		t.Errorf("a condition wrote a logging command:\n%s", out)
	}
}

// The task.yaml parses, and every input the code reads is declared there.
func TestTaskYAML(t *testing.T) {
	data, err := os.ReadFile("task.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("\r")) {
		t.Error("task.yaml has a CR")
	}
	v, err := yamlite.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	declared := map[string]bool{}
	for _, in := range v.(map[string]any)["inputs"].([]any) {
		declared[task.EnvName(in.(map[string]any)["name"].(string))] = true
	}
	for _, n := range append(envNames, "INPUT_CHECKONLY") {
		if !declared[strings.TrimPrefix(n, "INPUT_")] {
			t.Errorf("%s is not declared", n)
		}
	}
}
