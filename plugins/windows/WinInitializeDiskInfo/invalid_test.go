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

const goodPath = `\\?\scsi#disk&ven_msft&prod_virtual_disk#1#{53f56307-b6bf-11d0-94f2-00a0c91efb8b}`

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
		{"diskNumber injection", map[string]string{"diskNumber": "1;echo INJECTED"}, "the input diskNumber"},
		{"uniqueid leading dash", map[string]string{"uniqueid": "-abc"}, "the input uniqueid"},
		{"uniqueid too long", map[string]string{"uniqueid": strings.Repeat("a", 257)}, "the input uniqueid"},
		{"uniqueid newline", map[string]string{"uniqueid": "a\nb"}, "the input uniqueid"},
		{"uniqueid tab", map[string]string{"uniqueid": "a\tb"}, "the input uniqueid"},
		{"uniqueid injection", map[string]string{"uniqueid": "x;echo INJECTED"}, "the input uniqueid"},
		{"uniqueid subshell", map[string]string{"uniqueid": "$(echo INJECTED)"}, "the input uniqueid"},
		{"uniqueid backtick", map[string]string{"uniqueid": "x`"}, "the input uniqueid"},
		{"uniqueid quote", map[string]string{"uniqueid": `x"`}, "the input uniqueid"},
		{"uniqueid pipe", map[string]string{"uniqueid": "x|y"}, "the input uniqueid"},
		{"path relative", map[string]string{"path": "disk1"}, "the input path"},
		{"path drive", map[string]string{"path": `C:\`}, "the input path"},
		{"path dot dot", map[string]string{"path": `..\x`}, "the input path"},
		{"path device", map[string]string{"path": `\\.\PhysicalDrive0`}, "the input path"},
		{"path prefix only", map[string]string{"path": `\\?\`}, "the input path"},
		{"path space", map[string]string{"path": `\\?\a b`}, "the input path"},
		{"path injection", map[string]string{"path": `\\?\x;echo INJECTED`}, "the input path"},
		{"path newline", map[string]string{"path": goodPath + "\nx"}, "the input path"},
		{"number and uniqueid", map[string]string{"diskNumber": "1", "uniqueid": "abc"}, "give only one of the inputs"},
		{"number and path", map[string]string{"diskNumber": "1", "path": goodPath}, "give only one of the inputs"},
		{"uniqueid and path", map[string]string{"uniqueid": "abc", "path": goodPath}, "give only one of the inputs"},
	}
	for _, s := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "diskNumber " + s, Inputs: map[string]string{"diskNumber": s}, Want: "the input diskNumber"},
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
	f.Add("1", "", "")
	f.Add("", "60022480ABCDEF01", "")
	f.Add("", "", goodPath)
	f.Add("-1", "-x", `C:\`)
	f.Add("1", "x;echo INJECTED", "")
	f.Add("$(echo INJECTED)", "`", "\n")
	f.Fuzz(func(t *testing.T, num, uid, path string) {
		in := map[string]string{"diskNumber": num, "uniqueid": uid, "path": path}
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
