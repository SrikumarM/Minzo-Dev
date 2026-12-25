// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// try runs the task with keyValue and secret and returns its stdout and error; no run may report a change.
func try(t testing.TB, keyValue, secret string, checkOnly bool) (string, error) {
	t.Helper()
	var out bytes.Buffer
	task.Out = &out
	if os.Setenv("INPUT_KEYVALUE", keyValue) != nil || os.Setenv("INPUT_SECRET", secret) != nil {
		t.Skip("the environment cannot hold the value")
	}
	defer os.Unsetenv("INPUT_KEYVALUE")
	defer os.Unsetenv("INPUT_SECRET")
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	if r.Changed {
		t.Fatal("the run reported a change")
	}
	return out.String(), err
}

// sets returns the variable lines a run wrote, as "name=value" for plain and "name.out=value" for outputs.
func sets(out string) []string {
	var got []string
	for _, l := range strings.Split(out, "\n") {
		rest, ok := strings.CutPrefix(l, "##mz[task.setvariable variable=")
		if !ok {
			continue
		}
		props, val, _ := strings.Cut(rest, "]")
		n, p, _ := strings.Cut(props, ";")
		if strings.Contains(p, "isOutput=true") {
			n += ".out"
		}
		got = append(got, n+"="+val)
	}
	return got
}

func TestSetFact(t *testing.T) {
	cases := []struct {
		name, in string
		want     []string // each fact as name=escaped value; every one is set plain and as an output
	}{
		{"one line", "region: kul", []string{"region=kul"}},
		{"lines", "region: kul\r\n\n  replicas:3  \nurl: http://x:80/a", []string{"region=kul", "replicas=3", "url=http://x:80/a"}},
		{"empty value", "empty:", []string{"empty="}},
		{"value with marks", "v: x;echo INJECTED $(echo INJECTED) `id` | & \"'", []string{"v=x%3Becho INJECTED $(echo INJECTED) `id` | & \"'"}},
		{"command in value", "v: ##mz[task.complete result=Failed]", []string{"v=##mz[task.complete result=Failed%5D"}},
		{"json", `{"region": "kul", "replicas": 3, "on": true, "none": null, "list": [1, "a"], "obj": {"a": 1}}`,
			[]string{"region=kul", "replicas=3", "on=true", "none=", "list=[1,\"a\"%5D", "obj={\"a\":1}"}},
		{"json multi-line string", `{"notes": "a\nb;c"}`, []string{"notes=a%0Ab%3Bc"}},
		{"json empty string", `{"e": ""}`, []string{"e="}},
		{"underscore names", "_a: 1\nB_2: 2", []string{"_a=1", "B_2=2"}},
	}
	for _, c := range cases {
		for _, checkOnly := range []bool{false, true} {
			out, err := try(t, c.in, "", checkOnly)
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			var want []string
			for _, w := range c.want {
				n, v, _ := strings.Cut(w, "=")
				want = append(want, n+"="+v, n+".out="+v)
			}
			if got := sets(out); strings.Join(got, "|") != strings.Join(want, "|") {
				t.Errorf("%s, checkOnly %v:\n got %q\nwant %q", c.name, checkOnly, got, want)
			}
			if strings.Contains(out, "setsecret") || strings.Contains(out, "isSecret") {
				t.Errorf("%s: marked secret:\n%s", c.name, out)
			}
			for _, l := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
				if strings.HasPrefix(l, "##") && !strings.HasPrefix(l, "##mz[task.setvariable variable=") {
					t.Errorf("%s: line %q could pass for a command", c.name, l)
				}
			}
		}
	}
}

func TestSecret(t *testing.T) {
	out, err := try(t, "token: s3;cret\nempty:", "true", false)
	if err != nil {
		t.Fatal(err)
	}
	want := "##mz[task.setsecret]s3%3Bcret\n" +
		"Set token (secret)\n" +
		"##mz[task.setvariable variable=token;isSecret=true]s3%3Bcret\n" +
		"##mz[task.setvariable variable=token;isOutput=true;isSecret=true]s3%3Bcret\n" +
		"Set empty (secret)\n" +
		"##mz[task.setvariable variable=empty;isSecret=true]\n" +
		"##mz[task.setvariable variable=empty;isOutput=true;isSecret=true]\n"
	if out != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
	// The mask comes before any line that holds the value, and no plain log line holds it.
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "s3") && !strings.HasPrefix(l, "##mz[") {
			t.Errorf("the secret reached a log line: %q", l)
		}
	}
}

func TestLongValue(t *testing.T) {
	if _, err := try(t, "big: "+strings.Repeat("a", 30000), "", false); err != nil {
		t.Errorf("a 30000 character value: %v", err)
	}
	if _, err := try(t, "big: "+strings.Repeat(";", 11000), "", false); err == nil {
		t.Error("a value over 32 KiB once escaped was taken")
	}
}
