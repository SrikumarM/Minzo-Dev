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

// TestInvalidInputs: every bad input fails before the Task Scheduler is read, so the fake records no call.
func TestInvalidInputs(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	cases := []checktest.Case{
		{"path relative", map[string]string{"path": "Minzo"}, "the input path"},
		{"path drive", map[string]string{"path": `C:\Minzo`}, "the input path"},
		{"path slash", map[string]string{"path": "/Minzo"}, "the input path"},
		{"path double backslash", map[string]string{"path": `\\`}, "the input path"},
		{"path empty segment", map[string]string{"path": `\Minzo\\x`}, "the input path"},
		{"path dot dot", map[string]string{"path": `\..\x`}, "the input path"},
		{"path dot", map[string]string{"path": `\.`}, "the input path"},
		{"path wildcard", map[string]string{"path": `\Min*`}, "the input path"},
		{"path new line", map[string]string{"path": "\\Minzo\n\\x"}, "the input path"},
		{"path leading dash", map[string]string{"path": `\-Minzo`}, "the input path"},
		{"path device", map[string]string{"path": `\CON`}, "the input path"},
		{"path too long", map[string]string{"path": `\` + strings.Repeat("p", 201)}, "the input path"},
		{"name with a backslash", map[string]string{"name": `Minzo\x`}, "the input name"},
		{"name dot dot", map[string]string{"name": ".."}, "the input name"},
		{"name wildcard", map[string]string{"name": "Minzo*"}, "the input name"},
		{"name new line", map[string]string{"name": "a\nb"}, "the input name"},
		{"name tab", map[string]string{"name": "a\tb"}, "the input name"},
		{"name leading dash", map[string]string{"name": "-x"}, "the input name"},
		{"name trailing dot", map[string]string{"name": "x."}, "the input name"},
		{"name pipe", map[string]string{"name": "x|Write-Output INJECTED"}, "the input name"},
		{"name quote", map[string]string{"name": `x"`}, "the input name"},
		{"name too long", map[string]string{"name": strings.Repeat("n", 201)}, "the input name"},
		// The first bad input is named.
		{"bad path and name", map[string]string{"path": "x", "name": "a|b"}, "the input path"},
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake(t)
		err := run(f)
		if left, _ := os.ReadDir(temp); len(left) > 0 {
			f.calls = append(f.calls, "a result file was written")
		}
		return f.calls, err
	})
}

// TestInjectionIsData: a payload that is a valid task name reaches the script as a JSON parameter only.
func TestInjectionIsData(t *testing.T) {
	for _, p := range []string{"x';Write-Output INJECTED;'", "$(Write-Output INJECTED)", "x`", "x&echo INJECTED", "%COMSPEC%", "x;echo INJECTED"} {
		fk := newFake(t)
		if _, _, _, err := runWith(t, fk, map[string]string{"name": p}); err != nil || fk.calls[0] != `Read \ `+p {
			t.Errorf("%q: %v %q", p, err, fk.calls)
		}
	}
}

func FuzzInputs(f *testing.F) {
	f.Add(`\`, "")
	f.Add(`\Minzo\`, "MinzoTestB")
	f.Add("", "")
	f.Add("Minzo", "a|b")
	f.Add(`\..\x`, "-x")
	f.Add(`\\`, "x';Write-Output INJECTED;'")
	f.Add("\\a\nb", "$(Write-Output INJECTED)")
	f.Fuzz(func(t *testing.T, path, name string) {
		if strings.ContainsRune(path+name, 0) {
			t.Skip("an environment variable cannot hold NUL")
		}
		task.Out = io.Discard
		t.Setenv("MZ_TEMP", t.TempDir())
		t.Setenv("INPUT_PATH", path)
		t.Setenv("INPUT_NAME", name)
		_, _, verr := readInputs()
		fk := newFake(t)
		err := run(fk)
		if verr != nil && (err == nil || len(fk.calls) > 0) {
			t.Fatalf("the inputs fail (%v), yet the run gave %v after calls %q", verr, err, fk.calls)
		}
		if verr == nil && err != nil {
			t.Fatalf("valid inputs, yet the run failed: %v", err)
		}
	})
}
