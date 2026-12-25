// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"
)

var invalidCases = []struct{ name, seconds, minutes, want string }{
	{"neither", "", "", "cannot wait for keyboard input"},
	{"whitespace only", "  ", "\n", "cannot wait for keyboard input"},
	{"both", "5", "1", "cannot both be set"},
	{"seconds 0", "0", "", "input seconds"},
	{"seconds -1", "-1", "", "input seconds"},
	{"seconds too many", "86401", "", "input seconds"},
	{"seconds huge", "99999999999999999999999", "", "input seconds"},
	{"seconds abc", "abc", "", "input seconds"},
	{"seconds 1.5", "1.5", "", "input seconds"},
	{"seconds 1s", "1s", "", "input seconds"},
	{"seconds injection", "1;echo INJECTED", "", "input seconds"},
	{"seconds macro", "$(echo 1)", "", "input seconds"},
	{"seconds backtick", "`1`", "", "input seconds"},
	{"seconds newline", "1\n2", "", "input seconds"},
	{"seconds pipe", "1|2", "", "input seconds"},
	{"minutes 0", "", "0", "input minutes"},
	{"minutes -5", "", "-5", "input minutes"},
	{"minutes too many", "", "1441", "input minutes"},
	{"minutes huge", "", "9223372036854775807", "input minutes"},
	{"minutes yes", "", "yes", "input minutes"},
	{"minutes ampersand", "", "1&2", "input minutes"},
	{"minutes quote", "", `"1"`, "input minutes"},
	{"bad seconds with minutes", "x", "1", "input seconds"},
}

// Every bad input fails before any wait or output.
func TestInvalid(t *testing.T) {
	for _, c := range invalidCases {
		for _, checkOnly := range []bool{false, true} {
			out, waits, err := try(t, c.seconds, c.minutes, checkOnly)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s: err = %v, want one naming %q", c.name, err, c.want)
			}
			if out != "" || len(waits) != 0 {
				t.Errorf("%s: a failed run wrote %q and waited %v", c.name, out, waits)
			}
		}
	}
}

// FuzzInputs: no panic; a failed run neither waits nor writes, and a good one waits once, at most a day.
func FuzzInputs(f *testing.F) {
	f.Add("30", "")
	f.Add("", "2")
	for _, c := range invalidCases {
		f.Add(c.seconds, c.minutes)
	}
	f.Fuzz(func(t *testing.T, seconds, minutes string) {
		out, waits, err := try(t, seconds, minutes, false)
		if err != nil {
			if out != "" || len(waits) != 0 {
				t.Fatalf("error %v after output %q, waits %v", err, out, waits)
			}
			return
		}
		if len(waits) != 1 || waits[0] <= 0 || waits[0] > 24*60*60*1e9 {
			t.Fatalf("waits %v", waits)
		}
	})
}
