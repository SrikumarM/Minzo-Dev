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

// TestInvalidInputs: a bad name fails before the service manager is read, so the fake records no call, and
// no result file is written.
func TestInvalidInputs(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	cases := []checktest.Case{
		{"name with a new line", map[string]string{"name": "Spool\ner"}, "the input name"},
		{"name with a tab", map[string]string{"name": "Spool\ter"}, "the input name"},
		{"name with a carriage return", map[string]string{"name": "Spooler\rx"}, "the input name"},
		{"name with DEL", map[string]string{"name": "a\x7fb"}, "the input name"},
		{"name injection over two lines", map[string]string{"name": "Spooler\nWrite-Output INJECTED"}, "the input name"},
		{"name too long", map[string]string{"name": strings.Repeat("s", 257)}, "the input name"},
		{"name too long wildcard", map[string]string{"name": strings.Repeat("*", 300)}, "the input name"},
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

// TestInjectionIsData: payloads that are valid one-line names reach the service manager only as data and match nothing.
func TestInjectionIsData(t *testing.T) {
	for _, p := range append(checktest.Injections, "x;echo INJECTED", `x\..\y`, "C:\\", "..") {
		_, _, svcs, err := runWith(t, newFake(), map[string]string{"name": p})
		if err != nil || len(svcs) != 0 {
			t.Errorf("%q: %v, %d services", p, err, len(svcs))
		}
	}
}

// FuzzInputs: any name either lists services or fails before reading anything; it never panics.
func FuzzInputs(f *testing.F) {
	for _, s := range []string{"Spooler", "Print Spooler", "Win*", "w?n*", "", "*", "Spool\ner", strings.Repeat("s", 257),
		"x';Write-Output INJECTED;'", "$(Write-Output INJECTED)", "`", "-x", "[a", `a\`, "(", "a{1001}"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		if strings.ContainsRune(name, 0) {
			t.Skip("an environment variable cannot hold NUL")
		}
		task.Out = io.Discard
		t.Setenv("MZ_TEMP", t.TempDir())
		t.Setenv("INPUT_NAME", name)
		_, verr := readInputs()
		fk := newFake()
		err := run(fk)
		if verr != nil && (err == nil || len(fk.calls) > 0) {
			t.Fatalf("the input fails (%v), yet the run gave %v after calls %q", verr, err, fk.calls)
		}
		if verr == nil && err != nil {
			t.Fatalf("a valid input, yet the run failed: %v", err)
		}
	})
}
