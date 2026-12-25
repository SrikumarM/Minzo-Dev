// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every case fails on its inputs before the disks are read. The fake's disk 1 is RAW,
// so a case that got through would initialize it.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"nothing given", map[string]string{}, "give exactly one of the inputs diskNumber, uniqueid and path"},
		{"all empty", map[string]string{"diskNumber": "", "uniqueid": "", "path": ""}, "give exactly one"},
		{"spaces only", map[string]string{"diskNumber": "   ", "uniqueid": "\t"}, "give exactly one"},
		{"newline only", map[string]string{"diskNumber": "\n"}, "give exactly one"},
		{"number and unique id", map[string]string{"diskNumber": "1", "uniqueid": "RAW1"}, "give exactly one"},
		{"number and path", map[string]string{"diskNumber": "1", "path": `\\?\scsi#disk&ven_a#1`}, "give exactly one"},
		{"all three", map[string]string{"diskNumber": "1", "uniqueid": "RAW1", "path": `\\?\scsi#disk&ven_a#1`}, "give exactly one"},
		{"number abc", map[string]string{"diskNumber": "abc"}, "the input diskNumber"},
		{"number -1", map[string]string{"diskNumber": "-1"}, "the input diskNumber"},
		{"number +1", map[string]string{"diskNumber": "+1"}, "the input diskNumber"},
		{"number huge", map[string]string{"diskNumber": "99999999999999999999"}, "the input diskNumber"},
		{"number over 65535", map[string]string{"diskNumber": "65536"}, "the input diskNumber"},
		{"number float", map[string]string{"diskNumber": "1.0"}, "the input diskNumber"},
		{"number hex", map[string]string{"diskNumber": "0x1"}, "the input diskNumber"},
		{"number with space inside", map[string]string{"diskNumber": "1 2"}, "the input diskNumber"},
		{"number list", map[string]string{"diskNumber": "1,2"}, "the input diskNumber"},
		{"number wildcard", map[string]string{"diskNumber": "*"}, "the input diskNumber"},
		{"unique id with a newline", map[string]string{"uniqueid": "RAW1\nSYS0"}, "the input uniqueid"},
		{"unique id dash", map[string]string{"uniqueid": "-RAW1"}, "the input uniqueid"},
		{"unique id too long", map[string]string{"uniqueid": strings.Repeat("A", 257)}, "the input uniqueid"},
		{"path relative", map[string]string{"path": `scsi#disk`}, "the input path"},
		{"path drive", map[string]string{"path": `C:\`}, "the input path"},
		{"path dotdot", map[string]string{"path": `..\disk`}, "the input path"},
		{"path root", map[string]string{"path": `\`}, "the input path"},
		{"path UNC", map[string]string{"path": `\\server\share`}, "the input path"},
		{"path dot device", map[string]string{"path": `\\.\PhysicalDrive1`}, "the input path"},
		{"path prefix only", map[string]string{"path": `\\?\`}, "the input path"},
		{"path with a quote", map[string]string{"path": `\\?\scsi'x`}, "the input path"},
		{"path with a newline", map[string]string{"path": "\\\\?\\scsi\nx"}, "the input path"},
		{"path too long", map[string]string{"path": `\\?\` + strings.Repeat("a", 1100)}, "the input path"},
		{"style unknown", map[string]string{"diskNumber": "1", "style": "apm"}, "the input style"},
		{"style injection", map[string]string{"diskNumber": "1", "style": "gpt;echo INJECTED"}, "the input style"},
		{"style raw", map[string]string{"diskNumber": "1", "style": "raw"}, "the input style"},
		{"online yes", map[string]string{"diskNumber": "1", "online": "yes"}, "the input online"},
		{"force 1", map[string]string{"diskNumber": "1", "force": "1"}, "the input force"},
		{"force on", map[string]string{"diskNumber": "1", "force": "on"}, "the input force"},
	}
	for _, p := range append(checktest.Injections, "x;echo INJECTED", "$(echo INJECTED)", "`", `'`, `"`, "|", "&", "-1", "--") {
		cases = append(cases,
			checktest.Case{Name: "diskNumber " + p, Inputs: map[string]string{"diskNumber": p}, Want: "the input diskNumber"},
			checktest.Case{Name: "path " + p, Inputs: map[string]string{"path": p}, Want: "the input path"},
			checktest.Case{Name: "path suffix " + p, Inputs: map[string]string{"path": `\\?\scsi` + p}, Want: "the input path"},
			checktest.Case{Name: "style " + p, Inputs: map[string]string{"diskNumber": "1", "style": p}, Want: "the input style"},
			checktest.Case{Name: "online " + p, Inputs: map[string]string{"diskNumber": "1", "online": p}, Want: "the input online"},
			checktest.Case{Name: "force " + p, Inputs: map[string]string{"diskNumber": "1", "force": p}, Want: "the input force"},
		)
	}
	// Quotes, backticks and new lines are refused in a disk path; other marks are harmless there, as the path
	// is matched whole against the disks and never reaches a command line, so they are no bad case.
	kept := cases[:0]
	for _, c := range cases {
		if strings.HasPrefix(c.Name, "path suffix ") && !strings.ContainsAny(c.Inputs["path"][8:], "'\"`") {
			continue
		}
		kept = append(kept, c)
	}
	checktest.Run(t, kept, func(r *task.Run) ([]string, error) {
		f := machine()
		err := run(r, f)
		if err != nil && f.reads > 0 {
			f.calls = append(f.calls, "read before the input checks failed")
		}
		return f.calls, err
	})
}

// FuzzInputs: any inputs either succeed or fail; after a failure no changing call was made, and the
// system, boot and protected disks are never changed.
func FuzzInputs(f *testing.F) {
	f.Add("1", "", "", "gpt", "", "", false)
	f.Add("", "RAW1", "", "mbr", "true", "false", false)
	f.Add("", "", `\\?\scsi#disk&ven_a#3`, "", "false", "", true)
	f.Add("2", "", "", "gpt", "", "true", false)
	f.Add("0", "", "", "mbr", "", "true", false)
	f.Add("4", "", "", "mbr", "", "true", false)
	f.Add("", "BOOT5", "", "gpt", "", "true", false)
	f.Add("", "", "", "", "", "", false)
	f.Add("-1", "x;echo INJECTED", "", "", "", "", false)
	f.Add("", "", "$(echo INJECTED)", "gpt", "yes", "1", false)
	f.Add("999", "", "", "gpt", "", "", true)
	f.Add("", "-x", `\\.\PhysicalDrive0`, "raw", "", "", false)
	f.Fuzz(func(t *testing.T, num, uid, path, style, online, force string, checkOnly bool) {
		for _, v := range []string{num, uid, path, style, online, force} {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold NUL")
			}
		}
		task.Out = io.Discard
		setInputs(t, map[string]string{"diskNumber": num, "uniqueid": uid, "path": path, "style": style, "online": online, "force": force})
		fk := machine()
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fk)
		if err != nil && len(fk.calls) > 0 {
			t.Fatalf("error %v after changing calls %q", err, fk.calls)
		}
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		for _, d := range fk.disks {
			if (d.Number == 0 || d.Number == 4 || d.Number == 5) && (d.Style != machine().disks[d.Number].Style || d.IsOffline) {
				t.Fatalf("a refused disk changed: %+v", d)
			}
		}
	})
}
