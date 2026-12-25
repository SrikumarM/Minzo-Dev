// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every bad input fails before the rules are read, so the fake records no call.
func TestInvalidInputs(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	cases := []checktest.Case{
		{"name new line", map[string]string{"name": "Minzo\nx"}, "the input name"},
		{"name injection on a second line", map[string]string{"name": "x\nWrite-Output INJECTED"}, "the input name"},
		{"name tab", map[string]string{"name": "a\tb"}, "the input name"},
		{"name too long", map[string]string{"name": strings.Repeat("n", 1025)}, "the input name"},
		{"group new line", map[string]string{"group": "a\nb"}, "the input group"},
		{"group control", map[string]string{"group": "a\x01"}, "the input group"},
		{"group too long", map[string]string{"group": strings.Repeat("g", 1025)}, "the input group"},
		{"direction unknown", map[string]string{"direction": "inbound"}, "the input direction"},
		{"direction both", map[string]string{"direction": "in,out"}, "the input direction"},
		{"direction injection", map[string]string{"direction": "in;echo INJECTED"}, "the input direction"},
		{"direction leading dash", map[string]string{"direction": "-in"}, "the input direction"},
		{"enabled yes", map[string]string{"enabled": "yes"}, "the input enabled"},
		{"enabled 1", map[string]string{"enabled": "1"}, "the input enabled"},
		{"enabled injection", map[string]string{"enabled": "true|x"}, "the input enabled"},
		// The first bad input is named.
		{"bad name and direction", map[string]string{"name": "a\nb", "direction": "x"}, "the input name"},
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(f)
		if left, _ := os.ReadDir(temp); len(left) > 0 {
			f.calls = append(f.calls, "a result file was written")
		}
		return f.calls, err
	})
}

// TestInjectionIsData: payloads never reach PowerShell (the script takes no parameters) and match no rule.
func TestInjectionIsData(t *testing.T) {
	for _, p := range checktest.Injections {
		for _, k := range []string{"name", "group"} {
			if _, _, rs, err := runWith(t, newFake(), map[string]string{k: p}); err != nil || len(rs) != 0 {
				t.Errorf("%s %q: %v %d", k, p, err, len(rs))
			}
		}
	}
}

func FuzzInputs(f *testing.F) {
	f.Add("MinzoTestRule", "", "", "")
	f.Add("Minzo*", "Minzo apps", "in", "true")
	f.Add("", "", "", "")
	f.Add("a\nb", "@FirewallAPI.dll,-32752", "inbound", "yes")
	f.Add("x';Write-Output INJECTED;'", "$(Write-Output INJECTED)", "-in", "1")
	f.Add("[a", `a\`, "OUT", "any")
	f.Fuzz(func(t *testing.T, name, group, direction, enabled string) {
		if strings.ContainsRune(name+group+direction+enabled, 0) {
			t.Skip("an environment variable cannot hold NUL")
		}
		task.Out = io.Discard
		t.Setenv("MZ_TEMP", t.TempDir())
		t.Setenv("INPUT_NAME", name)
		t.Setenv("INPUT_GROUP", group)
		t.Setenv("INPUT_DIRECTION", direction)
		t.Setenv("INPUT_ENABLED", enabled)
		_, verr := readInputs()
		fk := newFake()
		err := run(fk)
		if verr != nil && (err == nil || len(fk.calls) > 0) {
			t.Fatalf("the inputs fail (%v), yet the run gave %v after calls %q", verr, err, fk.calls)
		}
		if verr == nil && err != nil {
			t.Fatalf("valid inputs, yet the run failed: %v", err)
		}
	})
}
