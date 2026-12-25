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

const goodPath = `\\?\scsi#disk&ven_nvme&prod_x#1#{53f56307-b6bf-11d0-94f2-00a0c91efb8b}`

// TestInvalidInputs: every bad input fails before anything is read, so the fake records no call and no
// result file is written.
func TestInvalidInputs(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	cases := []checktest.Case{
		{"diskNumber letters", map[string]string{"diskNumber": "abc"}, "the input diskNumber"},
		{"diskNumber negative", map[string]string{"diskNumber": "-1"}, "the input diskNumber"},
		{"diskNumber huge", map[string]string{"diskNumber": "99999999999999999999"}, "the input diskNumber"},
		{"diskNumber injection", map[string]string{"diskNumber": "1;echo INJECTED"}, "the input diskNumber"},
		{"uniqueId leading dash", map[string]string{"uniqueId": "-abc"}, "the input uniqueId"},
		{"uniqueId too long", map[string]string{"uniqueId": strings.Repeat("a", 257)}, "the input uniqueId"},
		{"uniqueId newline", map[string]string{"uniqueId": "a\nb"}, "the input uniqueId"},
		{"uniqueId injection", map[string]string{"uniqueId": "x;echo INJECTED"}, "the input uniqueId"},
		{"uniqueId subshell", map[string]string{"uniqueId": "$(echo INJECTED)"}, "the input uniqueId"},
		{"uniqueId backtick", map[string]string{"uniqueId": "x`"}, "the input uniqueId"},
		{"uniqueId quote", map[string]string{"uniqueId": `x'`}, "the input uniqueId"},
		{"path relative", map[string]string{"path": "disk1"}, "the input path"},
		{"path drive", map[string]string{"path": `C:\`}, "the input path"},
		{"path dot dot", map[string]string{"path": `..\x`}, "the input path"},
		{"path device", map[string]string{"path": `\\.\PhysicalDrive0`}, "the input path"},
		{"path space", map[string]string{"path": `\\?\a b`}, "the input path"},
		{"path pipe", map[string]string{"path": `\\?\a|b`}, "the input path"},
		{"path newline", map[string]string{"path": goodPath + "\nx"}, "the input path"},
		{"number and uniqueId", map[string]string{"diskNumber": "1", "uniqueId": "abc"}, "give only one of the inputs"},
		{"number and path", map[string]string{"diskNumber": "1", "path": goodPath}, "give only one of the inputs"},
		{"uniqueId and path", map[string]string{"uniqueId": "abc", "path": goodPath}, "give only one of the inputs"},
		{"filter unknown", map[string]string{"filter": "disks"}, "the input filter"},
		{"filter snake case", map[string]string{"filter": "physical_disk"}, "the input filter"},
		{"filter one bad of two", map[string]string{"filter": "partitions\nvolume"}, "the input filter"},
		{"filter none with others", map[string]string{"filter": "none,partitions"}, "the input filter"},
		{"filter injection", map[string]string{"filter": "partitions;echo INJECTED"}, "the input filter"},
		{"filter star", map[string]string{"filter": "*"}, "the input filter"},
	}
	for _, s := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "diskNumber " + s, Inputs: map[string]string{"diskNumber": s}, Want: "the input diskNumber"},
			checktest.Case{Name: "path " + s, Inputs: map[string]string{"path": s}, Want: "the input path"},
			checktest.Case{Name: "filter " + s, Inputs: map[string]string{"filter": s}, Want: "the input filter"})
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
	f.Add("", "", "", "")
	f.Add("1", "", "", "volumes")
	f.Add("", "eui.0025380000000002", "", "none")
	f.Add("", "", goodPath, "physicalDisk,win32DiskDrive")
	f.Add("-1", "-x", `C:\`, "disks")
	f.Add("1", "x;echo INJECTED", "", "none,partitions")
	f.Add("$(echo INJECTED)", "`", "\n", "*")
	f.Fuzz(func(t *testing.T, num, uid, path, filter string) {
		in := map[string]string{"diskNumber": num, "uniqueId": uid, "path": path, "filter": filter}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold NUL")
			}
		}
		task.Out = io.Discard
		t.Setenv("MZ_TEMP", t.TempDir())
		setInputs(t, in)
		_, _, verr := readInputs()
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
