// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake is a machine's disks. Change updates them, so a second run sees the first run's result.
type fake struct {
	disks     []disk
	prot      map[string]string
	notAdmin  bool
	readErr   error
	changeErr error
	calls     []string
	reads     int
}

func (f *fake) Disks() ([]disk, error) {
	f.reads++
	return slices.Clone(f.disks), f.readErr
}

func (f *fake) Protected() (map[string]string, error) { return f.prot, nil }
func (f *fake) Elevated() bool                        { return !f.notAdmin }

func (f *fake) Change(d disk, action, style string) error {
	f.calls = append(f.calls, action)
	if f.changeErr != nil {
		return f.changeErr
	}
	for i := range f.disks {
		if f.disks[i].Number != d.Number {
			continue
		}
		switch action {
		case "online":
			f.disks[i].IsOffline = false
		case "offline":
			f.disks[i].IsOffline = true
		case "writable":
			f.disks[i].IsReadOnly = false
		case "clear":
			f.disks[i].Style, f.disks[i].AccessPaths = "RAW", nil
		case "initialize":
			f.disks[i].Style = style
		}
	}
	return nil
}

const sysVol = `\\?\volume{11111111-1111-1111-1111-111111111111}\`

func machine() *fake {
	return &fake{
		disks: []disk{
			{Number: 0, UniqueID: "SYS0", Path: `\\?\scsi#disk&ven_a#0`, Style: "GPT", Name: "System", IsSystem: true, IsBoot: true,
				AccessPaths: []string{`C:\`, `\\?\Volume{11111111-1111-1111-1111-111111111111}\`}},
			{Number: 1, UniqueID: "RAW1", Path: `\\?\scsi#disk&ven_a#1`, Style: "RAW", Name: "New"},
			{Number: 2, UniqueID: "MBR2", Path: `\\?\scsi#disk&ven_a#2`, Style: "MBR", Name: "Old", AccessPaths: []string{`E:\`}},
			{Number: 3, UniqueID: "OFF3", Path: `\\?\scsi#disk&ven_a#3`, Style: "RAW", IsOffline: true, IsReadOnly: true},
			{Number: 4, UniqueID: "AGT4", Path: `\\?\scsi#disk&ven_a#4`, Style: "GPT", AccessPaths: []string{`\\?\Volume{44444444-4444-4444-4444-444444444444}\`}},
			{Number: 5, UniqueID: "BOOT5", Path: `\\?\scsi#disk&ven_a#5`, Style: "MBR", IsBoot: true},
			{Number: 6, UniqueID: "GPT6", Path: `\\?\scsi#disk&ven_a#6`, Style: "GPT", IsOffline: true},
		},
		prot: map[string]string{sysVol: `the Windows folder C:\Windows`,
			`\\?\volume{44444444-4444-4444-4444-444444444444}\`: `the agent's folder D:\agent`},
	}
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, k := range []string{"diskNumber", "uniqueid", "path", "style", "online", "force"} {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name   string
		inputs map[string]string
		calls  string // of the first run; a second run must make none
		out    string
	}{
		{"raw to gpt", map[string]string{"diskNumber": "1"}, "initialize", "Changing: initialize disk 1 with the partition style GPT"},
		{"raw to mbr by unique id", map[string]string{"uniqueid": "raw1", "style": "MBR"}, "initialize", "partition style MBR"},
		{"by path ignoring case", map[string]string{"path": `\\?\SCSI#DISK&VEN_A#1`}, "initialize", ""},
		{"already mbr", map[string]string{"diskNumber": "2", "style": "mbr"}, "", "already has the partition style MBR"},
		{"other style with force", map[string]string{"diskNumber": "2", "force": "true"}, "clear|initialize", "erase every partition and all data on disk 2"},
		{"same style with force is left", map[string]string{"diskNumber": "2", "style": "mbr", "force": "true"}, "", ""},
		{"offline read-only raw", map[string]string{"diskNumber": "3"}, "online|writable|initialize", "bring disk 3 online"},
		{"offline raw kept offline", map[string]string{"diskNumber": "3", "online": "false"}, "online|writable|initialize|offline", "take disk 3 offline"},
		{"offline gpt brought online", map[string]string{"diskNumber": "6"}, "online", ""},
		{"offline gpt left offline", map[string]string{"diskNumber": "6", "online": "false"}, "", ""},
		{"online mbr taken offline", map[string]string{"diskNumber": "2", "style": "mbr", "online": "false"}, "offline", "Changing: take disk 2 offline"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.inputs)
			f := machine()
			before := slices.Clone(f.disks)

			var out bytes.Buffer
			task.Out = &out
			r := &task.Run{CheckOnly: true}
			if err := run(r, f); err != nil {
				t.Fatalf("checkOnly: %v", err)
			}
			if len(f.calls) > 0 || !slices.EqualFunc(before, f.disks, sameDisk) {
				t.Fatalf("checkOnly changed something: %q", f.calls)
			}
			if r.Changed != (tt.calls != "") {
				t.Errorf("checkOnly changed = %v", r.Changed)
			}
			if tt.calls != "" && !strings.Contains(out.String(), "Would ") {
				t.Errorf("checkOnly log lacks Would:\n%s", out.String())
			}

			out.Reset()
			r = &task.Run{}
			if err := run(r, f); err != nil {
				t.Fatalf("run: %v", err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != (tt.calls != "") {
				t.Errorf("calls %q changed %v, want %q", got, r.Changed, tt.calls)
			}
			if !strings.Contains(out.String(), tt.out) {
				t.Errorf("log lacks %q:\n%s", tt.out, out.String())
			}
			if !strings.Contains(out.String(), "variable=diskNumber;isOutput=true]") {
				t.Errorf("no diskNumber output:\n%s", out.String())
			}

			f.calls = nil
			r = &task.Run{}
			if err := run(r, f); err != nil || r.Changed || len(f.calls) > 0 {
				t.Errorf("second run: %v, changed %v, calls %q", err, r.Changed, f.calls)
			}
		})
	}
}

func sameDisk(a, b disk) bool {
	return a.Number == b.Number && a.Style == b.Style && a.IsOffline == b.IsOffline && a.IsReadOnly == b.IsReadOnly
}

// TestRefused: the system disk, the boot disk, a disk holding protected folders and a missing disk fail,
// also with force and checkOnly, before any change.
func TestRefused(t *testing.T) {
	tests := []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"system disk", map[string]string{"diskNumber": "0", "force": "true"}, "disk 0 is the system disk"},
		{"system disk same style", map[string]string{"diskNumber": "0"}, "disk 0 is the system disk"},
		{"boot disk", map[string]string{"uniqueid": "BOOT5", "force": "true"}, "disk 5 is the boot disk"},
		{"agent's folder", map[string]string{"diskNumber": "4", "style": "mbr", "force": "true"}, `disk 4 holds the agent's folder D:\agent`},
		{"other style without force", map[string]string{"diskNumber": "2"}, "already initialized with the partition style MBR, not GPT; set force"},
		{"missing number", map[string]string{"diskNumber": "999"}, "the input diskNumber is 999, but this machine has no disk 999"},
		{"missing unique id", map[string]string{"uniqueid": "NOPE"}, `the input uniqueid is "NOPE", but no disk`},
		{"missing path", map[string]string{"path": `\\?\nope`}, `the input path is "\\\\?\\nope", but no disk`},
		{"unique id is not a pattern", map[string]string{"uniqueid": "RAW*"}, "no disk of this machine has that unique id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.inputs)
			for _, checkOnly := range []bool{true, false} {
				task.Out = &bytes.Buffer{}
				f := machine()
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, f)
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Errorf("checkOnly %v: err %v, want %q", checkOnly, err, tt.want)
				}
				if r.Changed || len(f.calls) > 0 {
					t.Errorf("checkOnly %v: changed %v calls %q", checkOnly, r.Changed, f.calls)
				}
			}
		})
	}
}

// TestSharedUniqueID: two disks with one unique id, as cloned virtual disks can have, are never guessed between.
func TestSharedUniqueID(t *testing.T) {
	setInputs(t, map[string]string{"uniqueid": "mbr2", "force": "true"})
	for _, checkOnly := range []bool{true, false} {
		task.Out = &bytes.Buffer{}
		f := machine()
		f.disks = append(f.disks, disk{Number: 7, UniqueID: "MBR2", Path: `\\?\scsi#disk&ven_a#7`, Style: "MBR"})
		r := &task.Run{CheckOnly: checkOnly}
		if err := run(r, f); err == nil || !strings.Contains(err.Error(), "the input uniqueid matches 2 disks (2 and 7)") || r.Changed || len(f.calls) > 0 {
			t.Errorf("checkOnly %v: err %v, changed %v, calls %q", checkOnly, err, r.Changed, f.calls)
		}
	}
	setInputs(t, map[string]string{"path": `\\?\scsi#disk&ven_a#2`, "force": "true"})
	f := machine()
	f.disks = append(f.disks, disk{Number: 7, UniqueID: "MBR2", Path: `\\?\scsi#disk&ven_a#7`, Style: "MBR"})
	task.Out = &bytes.Buffer{}
	if err := run(&task.Run{}, f); err != nil || strings.Join(f.calls, ",") != "clear,initialize" {
		t.Errorf("by path: %v, calls %q", err, f.calls)
	}
}

func TestErrors(t *testing.T) {
	task.Out = &bytes.Buffer{}
	setInputs(t, map[string]string{"diskNumber": "1"})

	f := machine()
	f.readErr = errors.New("the PowerShell module Storage is not installed on this agent; install it first")
	if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), "Storage is not installed") {
		t.Errorf("read error: %v", err)
	}

	f = machine()
	f.notAdmin = true
	r := &task.Run{}
	if err := run(r, f); err == nil || !strings.Contains(err.Error(), "needs an agent running as administrator") || r.Changed || len(f.calls) > 0 {
		t.Errorf("not admin: %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, f); err != nil || !r.Changed {
		t.Errorf("not admin, checkOnly: %v, changed %v", err, r.Changed)
	}
	setInputs(t, map[string]string{"diskNumber": "2", "style": "mbr"})
	if err := run(&task.Run{}, f); err != nil {
		t.Errorf("not admin, nothing to change: %v", err)
	}

	setInputs(t, map[string]string{"diskNumber": "1"})
	f = machine()
	f.changeErr = errors.New("disk 1 is no longer the disk this task checked; run the task again")
	r = &task.Run{}
	if err := run(r, f); err == nil || !strings.Contains(err.Error(), "initialize disk 1") || !strings.Contains(err.Error(), "no longer the disk") || !r.Changed {
		t.Errorf("change error: %v, changed %v", err, r.Changed)
	}
}
