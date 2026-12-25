// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"
)

var invalidCases = []struct{ name, keyValue, secret, want string }{
	{"missing", "", "", "keyValue is required"},
	{"spaces", "   ", "", "keyValue is required"},
	{"newline only", "\n", "", "keyValue is required"},
	{"tabs and newlines", "\t\r\n\t", "", "keyValue is required"},
	{"no colon", "region kul", "", "keyValue line 1"},
	{"no colon on line 3", "a: 1\n\nb", "", "keyValue line 3"},
	{"empty name", ": v", "", "input keyValue"},
	{"name with a space", "my var: v", "", "input keyValue"},
	{"name with a dot", "a.b: v", "", "input keyValue"},
	{"predefined name", "System.Debug: true", "", "input keyValue"},
	{"name starts with a digit", "1a: v", "", "input keyValue"},
	{"name starts with a hyphen", "-a: v", "", "input keyValue"},
	{"name a path", "../x: v", "", "input keyValue"},
	{"name semicolon", "x;echo INJECTED: v", "", "input keyValue"},
	{"name macro", "$(echo INJECTED): v", "", "input keyValue"},
	{"name backtick", "x`id`: v", "", "input keyValue"},
	{"name quote", `"x": v`, "", "input keyValue"},
	{"name bracket", "x]: v", "", "input keyValue"},
	{"name pipe", "x|y: v", "", "input keyValue"},
	{"name ampersand", "x&y: v", "", "input keyValue"},
	{"name non-ASCII", "wé: v", "", "input keyValue"},
	{"name too long", strings.Repeat("a", 101) + ": v", "", "input keyValue"},
	{"changed", "changed: true", "", "cannot set changed"},
	{"Changed", "Changed: true", "", "cannot set changed"},
	{"twice", "a: 1\nb: 2\na: 3", "", "sets a twice"},
	{"twice other case", "a: 1\nA: 2", "", "sets A twice"},
	{"json broken", `{"a": 1`, "", "not one JSON object"},
	{"json trailing data", `{"a": 1} x`, "", "not one JSON object"},
	{"json two objects", `{"a": 1}{"b": 2}`, "", "not one JSON object"},
	{"json array", `{[1]}`, "", "not one JSON object"},
	{"json empty", `{}`, "", "holds no variable"},
	{"json bad name", `{"a b": 1}`, "", "input keyValue"},
	{"json twice", `{"a": 1, "a": 2}`, "", "sets a twice"},
	{"json NUL", `{"a": "x\u0000y"}`, "", "not text"},
	{"json bad name newline", `{"a\nb": 1}`, "", "input keyValue"},
	{"bad UTF-8", "a: \xff\xfe", "", "not text"},
	{"too long", "a: " + strings.Repeat("x", 33000), "", "over 32 KiB"},
	{"secret yes", "a: 1", "yes", "input secret"},
	{"secret 1", "a: 1", "1", "input secret"},
	{"secret injection", "a: 1", "true;echo INJECTED", "input secret"},
}

// Every bad input fails before any variable is set or masked.
func TestInvalid(t *testing.T) {
	for _, c := range invalidCases {
		for _, checkOnly := range []bool{false, true} {
			out, err := try(t, c.keyValue, c.secret, checkOnly)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s: err = %v, want one naming %q", c.name, err, c.want)
			}
			if out != "" {
				t.Errorf("%s: a failed run wrote %q", c.name, out)
			}
		}
	}
}

// FuzzInputs: no panic; a failed run writes nothing, and a good one sets only valid names.
func FuzzInputs(f *testing.F) {
	f.Add("region: kul", "false")
	f.Add(`{"a": [1, {"b": null}], "c": "d"}`, "true")
	for _, c := range invalidCases {
		f.Add(c.keyValue, c.secret)
	}
	f.Fuzz(func(t *testing.T, keyValue, secret string) {
		out, err := try(t, keyValue, secret, false)
		if err != nil {
			if out != "" {
				t.Fatalf("error %v after output %q", err, out)
			}
			return
		}
		for _, l := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
			rest, ok := strings.CutPrefix(l, "##mz[task.setvariable variable=")
			switch {
			case ok:
				if i := strings.IndexAny(rest, ";]"); i < 0 || !name.MatchString(rest[:i]) {
					t.Fatalf("line %q sets a bad name", l)
				}
			case strings.HasPrefix(l, "##") && !strings.HasPrefix(l, "##mz[task.setsecret]"):
				t.Fatalf("line %q could pass for a command", l)
			}
		}
	})
}
