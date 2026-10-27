// SPDX-License-Identifier: Apache-2.0

package tasks

import "testing"

func TestCond(t *testing.T) {
	ins := []Input{{Name: "a"}, {Name: "b", Aliases: []string{"bee"}}, {Name: "c"}}
	tests := []struct {
		cond string
		vals map[string]string
		want bool
	}{
		{"a = x", map[string]string{"a": "X"}, true},
		{"a = x", map[string]string{"a": "y"}, false},
		{"a = Run a service", map[string]string{"a": "run a service"}, true},
		{"a is empty", map[string]string{}, true},
		{"a is empty", map[string]string{"a": "x"}, false},
		// and binds tighter than or: a = x or (b = y and c = z).
		{"a = x or b = y and c = z", map[string]string{"a": "x"}, true},
		{"a = x or b = y and c = z", map[string]string{"b": "y"}, false},
		{"a = x or b = y and c = z", map[string]string{"b": "y", "c": "z"}, true},
		// Bare words after or continue the value list: c = z and (a = x or y or w v).
		{"c = z and a = x or y or w v", map[string]string{"c": "z", "a": "w v"}, true},
		{"c = z and a = x or y or w v", map[string]string{"a": "y"}, false},
		{"bee = y (*extension*: prose)", map[string]string{"b": "y"}, true},
		// A condition that reads a macro is left to run time.
		{"a = x or b = y", map[string]string{"a": "x", "b": "$(v)"}, false},
	}
	for _, tt := range tests {
		c, err := parseCond(tt.cond, ins)
		if err != nil {
			t.Errorf("%q: %v", tt.cond, err)
			continue
		}
		if got := c.holds(func(n string) string { return tt.vals[n] }); got != tt.want {
			t.Errorf("%q with %v = %v, want %v", tt.cond, tt.vals, got, tt.want)
		}
	}
	for _, bad := range []string{"", "a", "a =", "a = x or", "a = x and", "d = x", "a is empty or y", "a != x"} {
		if _, err := parseCond(bad, ins); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}
