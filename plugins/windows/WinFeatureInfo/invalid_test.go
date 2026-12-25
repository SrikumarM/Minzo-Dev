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

// TestInvalidInputs: a bad name fails before anything is read, so the fake records no call at all.
func TestInvalidInputs(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	cases := []checktest.Case{
		{"name with a new line", map[string]string{"name": "Web-Server\nTelnet-Client"}, "the input name"},
		{"name injection on a second line", map[string]string{"name": "x\nWrite-Output INJECTED"}, "the input name"},
		{"name with a tab", map[string]string{"name": "Web\tServer"}, "the input name"},
		{"name with a carriage return", map[string]string{"name": "Web\rx"}, "the input name"},
		{"name with an escape", map[string]string{"name": "Web\x1b[31m"}, "the input name"},
		{"name too long", map[string]string{"name": strings.Repeat("w", 257)}, "the input name"},
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{server: true}
		err := run(f)
		if left, _ := os.ReadDir(temp); len(left) > 0 {
			f.calls = append(f.calls, "a result file was written")
		}
		return f.calls, err
	})
}

// TestInjectionIsData: payloads never reach PowerShell (the scripts take no parameters) and match no feature.
func TestInjectionIsData(t *testing.T) {
	for _, p := range append(checktest.Injections, `..\x`, "C:\\") {
		if _, _, fs, err := runWith(t, &fake{server: true}, map[string]string{"name": p}); err != nil || len(fs) != 0 {
			t.Errorf("%q: %v %d", p, err, len(fs))
		}
	}
}

func FuzzInputs(f *testing.F) {
	for _, s := range []string{"Web-Server", "web-*", "", "*", "?", "a\nb", strings.Repeat("w", 257), "x';Write-Output INJECTED;'",
		"$(Write-Output INJECTED)", "`", "-x", "[a", `a\`, "(", "a{1001}"} {
		f.Add(s, true)
		f.Add(s, false)
	}
	f.Fuzz(func(t *testing.T, name string, server bool) {
		if strings.ContainsRune(name, 0) {
			t.Skip("an environment variable cannot hold NUL")
		}
		task.Out = io.Discard
		t.Setenv("MZ_TEMP", t.TempDir())
		t.Setenv("INPUT_NAME", name)
		_, verr := readInputs()
		fk := &fake{server: server}
		err := run(fk)
		if verr != nil && (err == nil || len(fk.calls) > 0) {
			t.Fatalf("the input fails (%v), yet the run gave %v after calls %q", verr, err, fk.calls)
		}
		if verr == nil && err != nil {
			t.Fatalf("a valid input, yet the run failed: %v", err)
		}
	})
}
