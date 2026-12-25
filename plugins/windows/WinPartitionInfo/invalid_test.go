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
		{"diskNumber letters", map[string]string{"diskNumber": "abc"}, "the input diskNumber"},
		{"diskNumber negative", map[string]string{"diskNumber": "-1"}, "the input diskNumber"},
		{"diskNumber huge", map[string]string{"diskNumber": "99999999999999999999"}, "the input diskNumber"},
		{"diskNumber over 65535", map[string]string{"diskNumber": "65536"}, "the input diskNumber"},
		{"diskNumber decimal", map[string]string{"diskNumber": "1.5"}, "the input diskNumber"},
		{"diskNumber injection", map[string]string{"diskNumber": "1;echo INJECTED"}, "the input diskNumber"},
		{"diskNumber subshell", map[string]string{"diskNumber": "$(echo INJECTED)"}, "the input diskNumber"},
		{"diskNumber newline", map[string]string{"diskNumber": "1\n2"}, "the input diskNumber"},
		{"partitionNumber zero", map[string]string{"partitionNumber": "0"}, "the input partitionNumber"},
		{"partitionNumber negative", map[string]string{"partitionNumber": "-2"}, "the input partitionNumber"},
		{"partitionNumber letters", map[string]string{"partitionNumber": "two"}, "the input partitionNumber"},
		{"partitionNumber pipe", map[string]string{"partitionNumber": "1|2"}, "the input partitionNumber"},
		{"driveLetter two letters", map[string]string{"driveLetter": "CD"}, "the input driveLetter"},
		{"driveLetter colon", map[string]string{"driveLetter": "C:"}, "the input driveLetter"},
		{"driveLetter digit", map[string]string{"driveLetter": "1"}, "the input driveLetter"},
		{"driveLetter dash", map[string]string{"driveLetter": "-"}, "the input driveLetter"},
		{"driveLetter backtick", map[string]string{"driveLetter": "`"}, "the input driveLetter"},
		{"driveLetter quote", map[string]string{"driveLetter": `"`}, "the input driveLetter"},
		{"driveLetter ampersand", map[string]string{"driveLetter": "&"}, "the input driveLetter"},
		{"driveLetter injection", map[string]string{"driveLetter": "C;echo INJECTED"}, "the input driveLetter"},
		{"driveLetter path", map[string]string{"driveLetter": `C:\`}, "the input driveLetter"},
		{"driveLetter non-ASCII", map[string]string{"driveLetter": "é"}, "the input driveLetter"},
		{"driveLetter with diskNumber", map[string]string{"driveLetter": "C", "diskNumber": "0"}, "the input driveLetter cannot be used"},
		{"driveLetter with partitionNumber", map[string]string{"driveLetter": "C", "partitionNumber": "1"}, "the input driveLetter cannot be used"},
	}
	for _, s := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "driveLetter " + s, Inputs: map[string]string{"driveLetter": s}, Want: "the input driveLetter"},
			checktest.Case{Name: "diskNumber " + s, Inputs: map[string]string{"diskNumber": s}, Want: "the input diskNumber"})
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
	f.Add("0", "3", "")
	f.Add("", "", "c")
	f.Add("abc", "0", "CD")
	f.Add("-1", "99999999999999999999", "C;echo INJECTED")
	f.Add("1", "", "C")
	f.Add("$(echo INJECTED)", "`", "\n")
	f.Fuzz(func(t *testing.T, disk, partition, letter string) {
		in := map[string]string{"diskNumber": disk, "partitionNumber": partition, "driveLetter": letter}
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
