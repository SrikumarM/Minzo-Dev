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

// TestInvalidInputs: every bad input fails before anything is read, so the fake records no call and no
// result file is written.
func TestInvalidInputs(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	cases := []checktest.Case{
		{"driveLetter two letters", map[string]string{"driveLetter": "CD"}, "the input driveLetter"},
		{"driveLetter colon", map[string]string{"driveLetter": "C:"}, "the input driveLetter"},
		{"driveLetter digit", map[string]string{"driveLetter": "1"}, "the input driveLetter"},
		{"driveLetter non-ASCII", map[string]string{"driveLetter": "é"}, "the input driveLetter"},
		{"driveLetter newline", map[string]string{"driveLetter": "C\nD"}, "the input driveLetter"},
		{"path relative", map[string]string{"path": "Volume{5bc7b88f-4d79-46e4-a5ba-fd6f62eca256}"}, "the input path"},
		{"path drive", map[string]string{"path": `C:\`}, "the input path"},
		{"path root", map[string]string{"path": `\`}, "the input path"},
		{"path dot dot", map[string]string{"path": `\\?\Volume{5bc7b88f-4d79-46e4-a5ba-fd6f62eca256}\..\x`}, "the input path"},
		{"path folder under volume", map[string]string{"path": `\\?\Volume{5bc7b88f-4d79-46e4-a5ba-fd6f62eca256}\x`}, "the input path"},
		{"path bad guid", map[string]string{"path": `\\?\Volume{5bc7b88f}\`}, "the input path"},
		{"path device", map[string]string{"path": `\\.\PhysicalDrive0`}, "the input path"},
		{"path newline", map[string]string{"path": "\\\\?\\Volume{5bc7b88f-4d79-46e4-a5ba-fd6f62eca256}\\\nx"}, "the input path"},
		{"label tab", map[string]string{"label": "a\tb"}, "the input label"},
		{"label too long", map[string]string{"label": strings.Repeat("x", 33)}, "the input label"},
		{"label leading dash", map[string]string{"label": "-Data"}, "the input label"},
		{"label quote", map[string]string{"label": `x"`}, "the input label"},
		{"label pipe", map[string]string{"label": "x|y"}, "the input label"},
		{"label colon", map[string]string{"label": "x:y"}, "the input label"},
		{"label star", map[string]string{"label": "x*"}, "the input label"},
		{"label slash", map[string]string{"label": `x\y`}, "the input label"},
		{"label newline", map[string]string{"label": "a\nb"}, "the input label"},
		{"letter and label", map[string]string{"driveLetter": "C", "label": "Data"}, "give only one of the inputs"},
		{"letter and path", map[string]string{"driveLetter": "C", "path": `\\?\Volume{5bc7b88f-4d79-46e4-a5ba-fd6f62eca256}\`}, "give only one of the inputs"},
		{"path and label", map[string]string{"label": "Data", "path": `\\?\Volume{5bc7b88f-4d79-46e4-a5ba-fd6f62eca256}\`}, "give only one of the inputs"},
	}
	for _, s := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "driveLetter " + s, Inputs: map[string]string{"driveLetter": s}, Want: "the input driveLetter"},
			checktest.Case{Name: "path " + s, Inputs: map[string]string{"path": s}, Want: "the input path"})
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

// FuzzInputs: any inputs either succeed or fail; failing inputs mean no read at all.
func FuzzInputs(f *testing.F) {
	f.Add("", "", "")
	f.Add("e", "", "")
	f.Add("", `\\?\Volume{5bc7b88f-4d79-46e4-a5ba-fd6f62eca256}\`, "")
	f.Add("", "", "Data")
	f.Add("CD", `C:\`, "-x")
	f.Add("C", "", "x;echo INJECTED")
	f.Add("$(echo INJECTED)", "`", "\n")
	f.Fuzz(func(t *testing.T, letter, path, label string) {
		in := map[string]string{"driveLetter": letter, "path": path, "label": label}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold NUL")
			}
		}
		task.Out = io.Discard
		t.Setenv("MZ_TEMP", t.TempDir())
		setInputs(t, in)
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
