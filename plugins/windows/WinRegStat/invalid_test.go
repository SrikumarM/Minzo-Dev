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

// TestInvalidInputs: every bad input fails before the registry is read and writes no result file.
func TestInvalidInputs(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	with := func(kv ...string) map[string]string {
		m := map[string]string{"path": `HKLM:\SOFTWARE\Minzo`, "name": ""}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []checktest.Case{
		{"path missing", map[string]string{}, "the input path is required"},
		{"path empty", with("path", ""), "the input path is required"},
		{"path spaces", with("path", "   "), "the input path is required"},
		{"path newlines only", with("path", "\n\r\n"), "the input path is required"},
		{"path no hive", with("path", `SOFTWARE\Minzo`), "the input path"},
		{"path unknown hive", with("path", `HKXX:\SOFTWARE`), "the input path"},
		{"path file path", with("path", `C:\Windows`), "the input path"},
		{"path relative", with("path", `.\x`), "the input path"},
		{"path dot dot", with("path", `HKLM:\SOFTWARE\..\SAM`), "the input path"},
		{"path dot", with("path", `HKLM:\.\SOFTWARE`), "the input path"},
		{"path empty key name", with("path", `HKLM:\SOFTWARE\\Minzo`), "the input path"},
		{"path long key name", with("path", `HKLM:\`+strings.Repeat("k", 256)), "the input path"},
		{"path newline inside", with("path", "HKLM:\\SOFTWARE\nHKLM:\\SAM"), "the input path"},
		{"path tab", with("path", "HKLM:\\SOFT\tWARE"), "the input path"},
		{"path leading dash", with("path", `-HKLM:\SOFTWARE`), "the input path"},
		{"path forward slash hive", with("path", `HKLM:/SOFTWARE`), "the input path"},
		{"name newline", with("name", "a\nb"), "the input name"},
		{"name tab", with("name", "a\tb"), "the input name"},
		{"name escape", with("name", "a\x1b[31m"), "the input name"},
		{"name too long", with("name", strings.Repeat("n", 16384)), "the input name"},
		{"bad path and name", with("path", "nope", "name", "a\nb"), "the input path"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "path injection " + p, Inputs: with("path", p), Want: "the input path"})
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

// TestInjectionsAreData: shell syntax in a key or value name is a name like any other: it is only read.
func TestInjectionsAreData(t *testing.T) {
	for _, p := range checktest.Injections {
		f := newFake()
		err, outs, _ := capture(t, f, map[string]string{"path": `HKLM:\SOFTWARE\` + p, "name": p})
		if err != nil || outs["exists"] != "false" || len(f.calls) != 1 || f.calls[0] != `HKLM\SOFTWARE\`+p {
			t.Errorf("%q: err %v, outputs %v, reads %q", p, err, outs, f.calls)
		}
	}
}

// FuzzInputs: any inputs succeed or fail, never panic, and a failed input check means no registry read.
func FuzzInputs(f *testing.F) {
	f.Add(`HKLM:\SOFTWARE\Minzo`, "")
	f.Add(`HKLM:\SOFTWARE\Minzo`, "Count")
	f.Add(`HKCU`, "(Default)")
	f.Add("", "")
	f.Add(`C:\Windows`, "a\nb")
	f.Add(`HKLM:\..\x`, strings.Repeat("n", 16384))
	f.Add("x;echo INJECTED", "$(echo INJECTED)")
	f.Add("HKLM:\\a\tb", "`")
	f.Fuzz(func(t *testing.T, path, name string) {
		if strings.ContainsRune(path+name, 0) {
			t.Skip("an environment variable cannot hold NUL")
		}
		task.Out = io.Discard
		t.Setenv("MZ_TEMP", t.TempDir())
		t.Setenv("INPUT_PATH", path)
		t.Setenv("INPUT_NAME", name)
		_, verr := readInputs()
		fk := newFake()
		err := run(fk)
		if verr != nil && (err == nil || len(fk.calls) > 0) {
			t.Fatalf("the inputs fail (%v), yet the run gave %v after reads %q", verr, err, fk.calls)
		}
		if verr == nil && err != nil {
			t.Fatalf("valid inputs, yet the run failed: %v", err)
		}
	})
}
