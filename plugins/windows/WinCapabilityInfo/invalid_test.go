// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every bad input fails before DISM is asked, so the fake records no call.
func TestInvalidInputs(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	abs := filepath.Join(os.TempDir(), "mz.log")
	sep := string(os.PathSeparator)
	cases := []checktest.Case{
		{"name tab", map[string]string{"name": "OpenSSH.*\tx"}, "the input name"},
		{"name control", map[string]string{"name": "Open\x1bSSH"}, "the input name"},
		{"name too long", map[string]string{"name": strings.Repeat("n", 257)}, "the input name"},
		{"source tab", map[string]string{"source": "D:\\FoD\tx"}, "the input source"},
		{"source too long", map[string]string{"source": strings.Repeat("s", 1025)}, "the input source"},
		{"disableWindowsUpdate yes", map[string]string{"disableWindowsUpdate": "yes"}, "the input disableWindowsUpdate"},
		{"disableWindowsUpdate 1", map[string]string{"disableWindowsUpdate": "1"}, "the input disableWindowsUpdate"},
		{"logLevel 4", map[string]string{"logLevel": "4"}, "the input logLevel"},
		{"logLevel negative", map[string]string{"logLevel": "-1"}, "the input logLevel"},
		{"logLevel word", map[string]string{"logLevel": "debug"}, "the input logLevel"},
		{"logLevel injection", map[string]string{"logLevel": "1;echo INJECTED"}, "the input logLevel"},
		{"logPath relative", map[string]string{"logPath": "dism.log"}, "the input logPath"},
		{"logPath leading dash", map[string]string{"logPath": "-dism.log"}, "the input logPath"},
		{"logPath dot dot", map[string]string{"logPath": abs + sep + ".." + sep + "x.log"}, "the input logPath"},
		{"logPath new line", map[string]string{"logPath": abs + "\nx"}, "the input logPath"},
		{"logPath device", map[string]string{"logPath": filepath.Join(os.TempDir(), "NUL")}, "the input logPath"},
		{"logPath pipe", map[string]string{"logPath": filepath.Join(os.TempDir(), "a|b")}, "the input logPath"},
		{"logPath device path", map[string]string{"logPath": `\\.\PhysicalDrive0`}, "the input logPath"},
		// The first bad input is named.
		{"bad name and logLevel", map[string]string{"name": "a\tb", "logLevel": "9"}, "the input name"},
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{}
		err := run(f)
		if left, _ := os.ReadDir(temp); len(left) > 0 {
			f.calls = append(f.calls, "a result file was written")
		}
		return f.calls, err
	})
}

// TestInjectionIsData: names and sources reach the script as JSON parameters, quoted into the pattern.
func TestInjectionIsData(t *testing.T) {
	for _, p := range checktest.Injections {
		f := &fake{}
		if _, _, cs, err := runWith(t, f, map[string]string{"name": p, "source": p}); err != nil || len(cs) != 0 || f.queries[0].Sources[0] != p {
			t.Errorf("%q: %v %d %v", p, err, len(cs), f.queries)
		}
	}
}

func FuzzInputs(f *testing.F) {
	f.Add("OpenSSH.*", "", "false", "", "")
	f.Add("", `D:\FoD`, "true", "2", filepath.Join(os.TempDir(), "mz.log"))
	f.Add("a\tb", "x\x01", "yes", "4", "dism.log")
	f.Add("x';Write-Output INJECTED;'", "$(Write-Output INJECTED)", "1", "-1", "-x")
	f.Add("[a", `a\`, "", "debug", `\\.\PhysicalDrive0`)
	f.Fuzz(func(t *testing.T, name, source, noUpdate, level, logPath string) {
		if strings.ContainsRune(name+source+noUpdate+level+logPath, 0) {
			t.Skip("an environment variable cannot hold NUL")
		}
		task.Out = io.Discard
		t.Setenv("MZ_TEMP", t.TempDir())
		for k, v := range map[string]string{"name": name, "source": source, "disableWindowsUpdate": noUpdate, "logLevel": level, "logPath": logPath} {
			t.Setenv("INPUT_"+task.EnvName(k), v)
		}
		_, verr := readInputs()
		fk := &fake{}
		err := run(fk)
		if verr != nil && (err == nil || len(fk.calls) > 0) {
			t.Fatalf("the inputs fail (%v), yet the run gave %v after calls %q", verr, err, fk.calls)
		}
		if verr == nil && err != nil {
			t.Fatalf("valid inputs, yet the run failed: %v", err)
		}
	})
}
