// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"pre negative", map[string]string{"preRebootDelay": "-1"}, "the input preRebootDelay"},
		{"pre too long", map[string]string{"preRebootDelay": "3601"}, "the input preRebootDelay"},
		{"pre huge", map[string]string{"preRebootDelay": "99999999999999999999"}, "the input preRebootDelay"},
		{"pre words", map[string]string{"preRebootDelay": "abc"}, "the input preRebootDelay"},
		{"pre decimal", map[string]string{"preRebootDelay": "1.5"}, "the input preRebootDelay"},
		{"pre with unit", map[string]string{"preRebootDelay": "10s"}, "the input preRebootDelay"},
		{"pre bool", map[string]string{"preRebootDelay": "true"}, "the input preRebootDelay"},
		{"post negative", map[string]string{"postRebootDelay": "-5"}, "the input postRebootDelay"},
		{"post too long", map[string]string{"postRebootDelay": "86400"}, "the input postRebootDelay"},
		{"post words", map[string]string{"postRebootDelay": "later"}, "the input postRebootDelay"},
		{"msg two lines", map[string]string{"msg": "one\ntwo"}, "the input msg"},
		{"msg CR", map[string]string{"msg": "one\rtwo"}, "the input msg"},
		{"msg tab", map[string]string{"msg": "one\ttwo"}, "the input msg"},
		{"msg escape", map[string]string{"msg": "one\x1b[31mtwo"}, "the input msg"},
		{"msg DEL", map[string]string{"msg": "one\x7f"}, "the input msg"},
		{"msg not UTF-8", map[string]string{"msg": "one\xfftwo"}, "the input msg"},
		{"msg too long", map[string]string{"msg": strings.Repeat("a", maxMsg+1)}, "the input msg"},
		{"msg huge", map[string]string{"msg": strings.Repeat("ä", 30000)}, "the input msg"},
	}
	// msg is free text: the markers are valid messages (TestMessage), so only the delays get them.
	for _, p := range checktest.Injections {
		cases = append(cases,
			checktest.Case{Name: "pre " + p, Inputs: map[string]string{"preRebootDelay": p}, Want: "the input preRebootDelay"},
			checktest.Case{Name: "post " + p, Inputs: map[string]string{"postRebootDelay": p}, Want: "the input postRebootDelay"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		var out bytes.Buffer
		task.Out = &out
		defer func() { task.Out = io.Discard }()
		err := run(r)
		return restartLines(out.String()), err
	})
}

// FuzzInputs: no panic; an error asks for no restart, and a success asks for exactly one, in range.
func FuzzInputs(f *testing.F) {
	for _, s := range [][3]string{{"0", "0", ""}, {"30", "3600", "patch night; [now] 100%"}, {"-1", "", ""}, {"3601", "", ""},
		{"", "abc", ""}, {"", "", "a\nb"}, {"", "", "x;echo INJECTED"}, {"", "", strings.Repeat("a", 201)}, {"1e3", "0x10", "\x1b"}} {
		f.Add(s[0], s[1], s[2], false)
		f.Add(s[0], s[1], s[2], true)
	}
	f.Fuzz(func(t *testing.T, pre, post, msg string, checkOnly bool) {
		if strings.ContainsRune(pre+post+msg, 0) {
			t.Skip("the environment cannot hold a NUL byte")
		}
		t.Setenv("INPUT_PREREBOOTDELAY", pre)
		t.Setenv("INPUT_POSTREBOOTDELAY", post)
		t.Setenv("INPUT_MSG", msg)
		var out bytes.Buffer
		task.Out = &out
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r)
		ls := restartLines(out.String())
		if err != nil {
			if r.Changed || len(ls) != 0 {
				t.Fatalf("error %v, yet changed %v and lines %q", err, r.Changed, ls)
			}
			return
		}
		want := 1
		if checkOnly {
			want = 0
		}
		if !r.Changed || len(ls) != want || len(commands(out.String())) != want {
			t.Fatalf("changed %v, lines %q, out %q", r.Changed, ls, out.String())
		}
		for _, v := range []string{pre, post} {
			if v = strings.TrimSpace(v); v != "" {
				if n, err := strconv.Atoi(v); err != nil || n < 0 || n > maxDelay {
					t.Fatalf("delay %q was taken", v)
				}
			}
		}
	})
}
