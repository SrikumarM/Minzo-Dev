// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

var invalidCases = func() []negtest.Case {
	base := map[string]string{"PREREBOOTDELAY": "10", "POSTREBOOTDELAY": "20", "MSG": "patch night"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"pre negative", w("PREREBOOTDELAY", "-1"), "input preRebootDelay"},
		{"pre too long", w("PREREBOOTDELAY", "3601"), "input preRebootDelay"},
		{"pre huge", w("PREREBOOTDELAY", "99999999999999999999"), "input preRebootDelay"},
		{"pre words", w("PREREBOOTDELAY", "abc"), "input preRebootDelay"},
		{"pre decimal", w("PREREBOOTDELAY", "1.5"), "input preRebootDelay"},
		{"pre hex", w("PREREBOOTDELAY", "0x10"), "input preRebootDelay"},
		{"pre with unit", w("PREREBOOTDELAY", "10s"), "input preRebootDelay"},
		{"pre bool", w("PREREBOOTDELAY", "yes"), "input preRebootDelay"},
		{"post negative", w("POSTREBOOTDELAY", "-5"), "input postRebootDelay"},
		{"post too long", w("POSTREBOOTDELAY", "86400"), "input postRebootDelay"},
		{"post huge", w("POSTREBOOTDELAY", "-99999999999999999999"), "input postRebootDelay"},
		{"post words", w("POSTREBOOTDELAY", "later"), "input postRebootDelay"},
		{"msg two lines", w("MSG", "one\ntwo"), "input msg"},
		{"msg CR", w("MSG", "one\rtwo"), "input msg"},
		{"msg tab", w("MSG", "one\ttwo"), "input msg"},
		{"msg escape", w("MSG", "one\x1b[31mtwo"), "input msg"},
		{"msg DEL", w("MSG", "one\x7f"), "input msg"},
		{"msg NUL", w("MSG", "one\x00two"), "input msg"},
		{"msg not UTF-8", w("MSG", "one\xfftwo"), "input msg"},
		{"msg too long", w("MSG", strings.Repeat("a", maxMsg+1)), "input msg"},
		{"msg huge", w("MSG", strings.Repeat("ä", 100000)), "input msg"},
	}
	// Free text: the markers are valid messages (TestMessage); only the line break and the NUL are not.
	for _, p := range negtest.Injections {
		if strings.ContainsAny(p[1], "\n\x00") {
			cases = append(cases, negtest.Case{Name: "msg " + p[0], In: w("MSG", p[1]), Want: "input msg"})
		}
	}
	cases = append(cases, negtest.Inject("PREREBOOTDELAY", base, "input preRebootDelay")...)
	cases = append(cases, negtest.Inject("POSTREBOOTDELAY", base, "input postRebootDelay")...)
	return cases
}()

// Every bad input fails before the task asks for a restart, in a real and a check-only run.
func TestInvalid(t *testing.T) {
	negtest.Run(t, invalidCases, func(t *testing.T, dir string) (string, negtest.Try) {
		return dir, func(checkOnly bool) (bool, []string, error) {
			var out bytes.Buffer
			task.Out = &out
			defer func() { task.Out = io.Discard }()
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r)
			return r.Changed, restartLines(out.String()), err
		}
	})
}

// FuzzInputs: no panic; an error asks for no restart, and a success asks for exactly one, in range.
func FuzzInputs(f *testing.F) {
	f.Add("0", "0", "", false)
	f.Add("30", "3600", "patch night; [now] 100%", true)
	for _, c := range invalidCases {
		f.Add(c.In["PREREBOOTDELAY"], c.In["POSTREBOOTDELAY"], c.In["MSG"], false)
	}
	f.Fuzz(func(t *testing.T, pre, post, msg string, checkOnly bool) {
		for k, v := range map[string]string{"PREREBOOTDELAY": pre, "POSTREBOOTDELAY": post, "MSG": msg} {
			if os.Setenv("INPUT_"+k, v) != nil {
				return // the environment cannot hold it (a NUL byte), so the agent cannot pass it
			}
			defer os.Unsetenv("INPUT_" + k)
		}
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
			if n, err := strconv.Atoi(strings.TrimSpace(v)); v != "" && strings.TrimSpace(v) != "" && (err != nil || n < 0 || n > maxDelay) {
				t.Fatalf("delay %q was taken", v)
			}
		}
	})
}
