// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every case fails on its inputs before the machine is read. Disk 1 has free space and
// partition E, so a case that got through could create, change or remove one.
func TestInvalidInputs(t *testing.T) {
	e := func(k, v string) map[string]string { return map[string]string{"driveLetter": "E", k: v} }
	cases := []checktest.Case{
		{"nothing given", map[string]string{}, "give the input driveLetter, or diskNumber and partitionNumber"},
		{"disk only", map[string]string{"diskNumber": "1"}, "give the input driveLetter, or diskNumber and partitionNumber"},
		{"spaces only", map[string]string{"driveLetter": "  ", "diskNumber": "\t"}, "give the input driveLetter"},
		{"newline only", map[string]string{"driveLetter": "\n"}, "give the input driveLetter"},
		{"size only", map[string]string{"partitionSize": "1GiB"}, "give the input driveLetter"},
		{"partition without disk", map[string]string{"partitionNumber": "2"}, "the input partitionNumber needs the input diskNumber"},
		{"letter two", e("driveLetter", "EF"), "the input driveLetter"},
		{"letter digit", e("driveLetter", "1"), "the input driveLetter"},
		{"letter path", e("driveLetter", `E:\`), "the input driveLetter"},
		{"letter relative", e("driveLetter", `..\E`), "the input driveLetter"},
		{"letter UNC", e("driveLetter", `\\server\share`), "the input driveLetter"},
		{"letter device", e("driveLetter", `\\.\E:`), "the input driveLetter"},
		{"letter colon", e("driveLetter", ":"), "the input driveLetter"},
		{"letter non-ASCII", e("driveLetter", "É"), "the input driveLetter"},
		{"letter newline", e("driveLetter", "E\nF"), "the input driveLetter"},
		{"disk abc", e("diskNumber", "abc"), "the input diskNumber"},
		{"disk -1", e("diskNumber", "-1"), "the input diskNumber"},
		{"disk huge", e("diskNumber", "99999999999999999999"), "the input diskNumber"},
		{"disk 65536", e("diskNumber", "65536"), "the input diskNumber"},
		{"disk float", e("diskNumber", "1.5"), "the input diskNumber"},
		{"partition 0", map[string]string{"diskNumber": "1", "partitionNumber": "0"}, "the input partitionNumber"},
		{"partition -1", map[string]string{"diskNumber": "1", "partitionNumber": "-1"}, "the input partitionNumber"},
		{"partition abc", map[string]string{"diskNumber": "1", "partitionNumber": "abc"}, "the input partitionNumber"},
		{"size abc", e("partitionSize", "abc"), "the input partitionSize"},
		{"size 0", e("partitionSize", "0"), "the input partitionSize"},
		{"size -2", e("partitionSize", "-2"), "the input partitionSize"},
		{"size float", e("partitionSize", "1.5GB"), "the input partitionSize"},
		{"size unknown unit", e("partitionSize", "1PB"), "the input partitionSize"},
		{"size unit only", e("partitionSize", "GiB"), "the input partitionSize"},
		{"size huge", e("partitionSize", "99999999999999999999"), "the input partitionSize"},
		{"size overflow", e("partitionSize", "16777216TiB"), "the input partitionSize"},
		{"size over the cap", e("partitionSize", "1048576TiB"), "the input partitionSize"},
		{"size newline", e("partitionSize", "1\nGB"), "the input partitionSize"},
		{"readOnly yes", e("readOnly", "yes"), "the input readOnly"},
		{"active 1", e("active", "1"), "the input active"},
		{"hidden on", e("hidden", "on"), "the input hidden"},
		{"offline no", e("offline", "no"), "the input offline"},
		{"mbrType unknown", e("mbrType", "ntfs"), "the input mbrType"},
		{"mbrType number", e("mbrType", "7"), "the input mbrType"},
		{"gptType unknown", e("gptType", "linux"), "the input gptType"},
		{"gptType short GUID", e("gptType", "{ebd0a0a2-b9e5-4433-87c0}"), "the input gptType"},
		{"gptType GUID with junk", e("gptType", "{ebd0a0a2-b9e5-4433-87c0-68b6b72699c7}x"), "the input gptType"},
		{"gptType wildcard", e("gptType", "*"), "the input gptType"},
		{"both types", map[string]string{"driveLetter": "E", "gptType": "basic_data", "mbrType": "ifs"}, "give the input gptType or mbrType, not both"},
		{"state unknown", e("state", "gone"), "the input state"},
		{"absent with size", map[string]string{"driveLetter": "E", "state": "absent", "partitionSize": "1GiB"}, "the input state is absent"},
		{"absent with a flag", map[string]string{"driveLetter": "E", "state": "absent", "hidden": "false"}, "the input state is absent"},
		{"absent with a type", map[string]string{"driveLetter": "E", "state": "absent", "gptType": "basic_data"}, "the input state is absent"},
	}
	for _, p := range append(checktest.Injections, "x;echo INJECTED", "$(echo INJECTED)", "`", `'`, `"`, "|", "&", "-E", "--", "E;x", "E|x") {
		cases = append(cases,
			checktest.Case{Name: "driveLetter " + p, Inputs: map[string]string{"driveLetter": p, "diskNumber": "1", "partitionSize": "1GiB"}, Want: "the input driveLetter"},
			checktest.Case{Name: "diskNumber " + p, Inputs: e("diskNumber", p), Want: "the input diskNumber"},
			checktest.Case{Name: "partitionNumber " + p, Inputs: map[string]string{"diskNumber": "1", "partitionNumber": p, "state": "absent"}, Want: "the input partitionNumber"},
			checktest.Case{Name: "partitionSize " + p, Inputs: e("partitionSize", p), Want: "the input partitionSize"},
			checktest.Case{Name: "gptType " + p, Inputs: e("gptType", p), Want: "the input gptType"},
			checktest.Case{Name: "mbrType " + p, Inputs: e("mbrType", p), Want: "the input mbrType"},
			checktest.Case{Name: "state " + p, Inputs: e("state", p), Want: "the input state"},
			checktest.Case{Name: "hidden " + p, Inputs: e("hidden", p), Want: "the input hidden"},
		)
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := machine()
		err := run(r, f)
		if err != nil && f.reads > 0 {
			f.calls = append(f.calls, "read before the input checks failed")
		}
		return f.calls, err
	})
}

// FuzzInputs: any inputs either succeed or fail; after a failure no changing call was made, and the
// protected partitions are never removed, shrunk, hidden, taken offline, made read-only or relettered.
func FuzzInputs(f *testing.F) {
	f.Add("G", "1", "", "5GiB", "", "", "", "", "", "", "", false)
	f.Add("E", "", "", "max", "true", "", "false", "true", "", "basic_data", "", false)
	f.Add("", "0", "3", "", "", "", "", "", "", "", "absent", false)
	f.Add("C", "", "", "1GiB", "", "", "true", "true", "", "", "", false)
	f.Add("D", "", "", "", "true", "", "", "", "", "", "absent", true)
	f.Add("K", "0", "3", "", "", "", "", "", "", "", "", false)
	f.Add("H", "2", "", "-1", "", "true", "", "", "fat32", "", "", false)
	f.Add("", "", "", "", "", "", "", "", "", "", "", false)
	f.Add("x;echo INJECTED", "-1", "0", "1.5GB", "yes", "1", "on", "no", "ntfs", "*", "gone", false)
	f.Add("E", "1", "2", "16777216TiB", "", "", "", "", "ifs", "basic_data", "", true)
	f.Fuzz(func(t *testing.T, letter, disk, num, size, ro, active, hidden, offline, mbr, gpt, state string, checkOnly bool) {
		in := map[string]string{"driveLetter": letter, "diskNumber": disk, "partitionNumber": num, "partitionSize": size, "readOnly": ro,
			"active": active, "hidden": hidden, "offline": offline, "mbrType": mbr, "gptType": gpt, "state": state}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold NUL")
			}
		}
		task.Out = io.Discard
		setInputs(t, in)
		fk := machine()
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fk)
		if err != nil && len(fk.calls) > 0 {
			t.Fatalf("error %v after changing calls %q", err, fk.calls)
		}
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		orig := machine().parts[:3] // the system, Windows and agent partitions
		for _, o := range orig {
			i := -1
			for k, p := range fk.parts {
				if p.DiskNumber == o.DiskNumber && p.PartitionNumber == o.PartitionNumber {
					i = k
				}
			}
			if i < 0 {
				t.Fatalf("protected partition %d/%d removed", o.DiskNumber, o.PartitionNumber)
			}
			p := fk.parts[i]
			if p.Size < o.Size || p.IsHidden || p.IsOffline || p.IsReadOnly || p.DriveLetter != o.DriveLetter {
				t.Fatalf("protected partition harmed: %+v", p)
			}
		}
	})
}
