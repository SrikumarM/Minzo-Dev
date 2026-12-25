// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

const (
	mib = 1 << 20
	gib = 1 << 30
)

// fake is a machine's disks and partitions. Changes update them, so a second run sees the first run's result.
type fake struct {
	disks     []disk
	parts     []partition
	prot      map[string]string
	min, max  uint64 // what SupportedSize returns
	notAdmin  bool
	changeErr error
	calls     []string
	reads     int
}

func (f *fake) List() ([]disk, []partition, error) {
	f.reads++
	return slices.Clone(f.disks), slices.Clone(f.parts), nil
}

func (f *fake) SupportedSize(partition) (uint64, uint64, error) { f.reads++; return f.min, f.max, nil }
func (f *fake) Protected() (map[string]string, error)           { return f.prot, nil }
func (f *fake) Elevated() bool                                  { return !f.notAdmin }

func (f *fake) Create(n newPartition) (partition, error) {
	f.calls = append(f.calls, fmt.Sprintf("create disk %d %s size %d gpt %s mbr %s active %v hidden %v", n.Disk.Number, n.Letter, n.Size, n.GptType, n.MbrType, n.Active, n.Hidden))
	if f.changeErr != nil {
		return partition{}, f.changeErr
	}
	size := n.Size
	if size == 0 {
		size = f.max
	}
	size -= size % mib // Windows rounds to the alignment
	p := partition{DiskNumber: n.Disk.Number, PartitionNumber: 9, DriveLetter: n.Letter, Offset: 77 * mib, Size: size, IsActive: n.Active, IsHidden: n.Hidden,
		GptType: n.GptType, MbrType: map[string]int{"": 7, "FAT32": 12, "Extended": 5}[n.MbrType]}
	f.parts = append(f.parts, p)
	return p, nil
}

func (f *fake) Change(d disk, p partition, action string, value any) error {
	f.calls = append(f.calls, fmt.Sprintf("%s %d/%d %v", action, p.DiskNumber, p.PartitionNumber, value))
	if f.changeErr != nil {
		return f.changeErr
	}
	i := slices.IndexFunc(f.parts, func(o partition) bool { return o.DiskNumber == p.DiskNumber && o.PartitionNumber == p.PartitionNumber })
	if i < 0 {
		return errors.New("no such partition in the fake")
	}
	q := &f.parts[i]
	switch action {
	case "remove":
		f.parts = slices.Delete(f.parts, i, i+1)
	case "resize":
		q.Size = value.(uint64)
	case "letter":
		q.DriveLetter = value.(string)
	case "active":
		q.IsActive = value.(bool)
	case "hidden":
		q.IsHidden = value.(bool)
	case "readOnly":
		q.IsReadOnly = value.(bool)
	case "offline":
		q.IsOffline = value.(bool)
	}
	return nil
}

const basic = "{ebd0a0a2-b9e5-4433-87c0-68b6b72699c7}"

func machine() *fake {
	return &fake{
		disks: []disk{
			{Number: 0, UniqueID: "SYS0", Style: "GPT", IsSystem: true, IsBoot: true},
			{Number: 1, UniqueID: "GPT1", Style: "GPT"},
			{Number: 2, UniqueID: "MBR2", Style: "MBR"},
			{Number: 3, UniqueID: "RAW3", Style: "RAW"},
			{Number: 4, UniqueID: "OFF4", Style: "GPT", IsOffline: true},
		},
		parts: []partition{
			{DiskNumber: 0, PartitionNumber: 1, Size: 100 * mib, GptType: "{c12a7328-f81f-11d2-ba4b-00a0c93ec93b}", IsSystem: true},
			{DiskNumber: 0, PartitionNumber: 3, DriveLetter: "C", Size: 10 * gib, GptType: basic, IsBoot: true,
				AccessPaths: []string{`C:\`, `\\?\Volume{c0000000-0000-0000-0000-000000000000}\`}},
			{DiskNumber: 0, PartitionNumber: 4, DriveLetter: "D", Size: 50 * gib, GptType: basic,
				AccessPaths: []string{`D:\`, `\\?\Volume{d0000000-0000-0000-0000-000000000000}\`}},
			{DiskNumber: 1, PartitionNumber: 2, DriveLetter: "E", Size: 10 * gib, Offset: 16 * mib, GptType: basic},
			{DiskNumber: 2, PartitionNumber: 1, DriveLetter: "F", Size: 4 * gib, MbrType: 7},
		},
		prot: map[string]string{
			`\\?\volume{c0000000-0000-0000-0000-000000000000}\`: `the Windows folder C:\Windows`,
			`\\?\volume{d0000000-0000-0000-0000-000000000000}\`: `the agent's folder D:\agent`,
		},
		min: 1 * gib, max: 20 * gib,
	}
}

var allInputs = []string{"driveLetter", "diskNumber", "partitionNumber", "partitionSize", "readOnly", "active", "hidden", "offline", "mbrType", "gptType", "state"}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, k := range allInputs {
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
		{"create on gpt", map[string]string{"driveLetter": "g", "diskNumber": "1", "partitionSize": "5GiB"}, "create disk 1 G size 5368709120 gpt  mbr  active false hidden false",
			"Changing: create a partition of 5368709120 bytes on disk 1 with the drive letter G"},
		{"create max with a type", map[string]string{"driveLetter": "G:", "diskNumber": "1", "partitionSize": "max", "gptType": "microsoft_recovery", "hidden": "true"},
			"create disk 1 G size 0 gpt {de94bba4-06d1-4d40-a16a-bfd50179d6ac} mbr  active false hidden true", "all the free space"},
		{"create decimal size not aligned", map[string]string{"driveLetter": "G", "diskNumber": "1", "partitionSize": "100 MB"}, "create disk 1 G size 100000000 gpt  mbr  active false hidden false", ""},
		{"create on mbr active fat32 read-only offline", map[string]string{"driveLetter": "H", "diskNumber": "2", "partitionSize": "-1", "mbrType": "fat32", "active": "true", "readOnly": "true", "offline": "true"},
			"create disk 2 H size 0 gpt  mbr FAT32 active true hidden false|readOnly 2/9 true|offline 2/9 true", "make the new partition read-only"},
		{"create on the system disk is fine", map[string]string{"driveLetter": "G", "diskNumber": "0", "partitionSize": "1GiB"}, "create disk 0 G size 1073741824 gpt  mbr  active false hidden false", ""},
		{"exists as asked", map[string]string{"driveLetter": "E", "partitionSize": "10GiB", "gptType": "basic_data"}, "", "Found partition 2 of disk 1 (E:)"},
		{"size within the tolerance", map[string]string{"driveLetter": "E", "partitionSize": "10737000000"}, "", ""},
		{"grow", map[string]string{"driveLetter": "e", "diskNumber": "1", "partitionSize": "12GiB"}, "resize 1/2 12884901888", "resize partition 2 of disk 1 (E:) from 10737418240 to 12884901888 bytes"},
		{"grow to max", map[string]string{"driveLetter": "E", "partitionSize": "max"}, "resize 1/2 21474836480", ""},
		{"shrink", map[string]string{"driveLetter": "E", "partitionSize": "2GiB"}, "resize 1/2 2147483648", ""},
		{"grow the Windows partition is fine", map[string]string{"driveLetter": "C", "partitionSize": "max"}, "resize 0/3 21474836480", ""},
		{"new letter by number", map[string]string{"diskNumber": "1", "partitionNumber": "2", "driveLetter": "K"}, "letter 1/2 K", "give partition 2 of disk 1 (E:) the drive letter K"},
		{"flags", map[string]string{"driveLetter": "E", "hidden": "true", "readOnly": "true", "offline": "true"}, "hidden 1/2 true|readOnly 1/2 true|offline 1/2 true", ""},
		{"flags already off", map[string]string{"driveLetter": "E", "hidden": "false", "readOnly": "false", "offline": "false", "active": "false"}, "", ""},
		{"active on mbr", map[string]string{"driveLetter": "F", "active": "true", "mbrType": "ifs"}, "active 2/1 true", "mark partition 1 of disk 2 (F:) active"},
		{"active false on gpt is a no-op", map[string]string{"driveLetter": "E", "active": "false"}, "", ""},
		{"remove", map[string]string{"driveLetter": "E", "state": "absent"}, "remove 1/2 <nil>", "remove partition 2 of disk 1 (E:) and all data on it"},
		{"remove by number", map[string]string{"diskNumber": "2", "partitionNumber": "1", "state": "absent"}, "remove 2/1 <nil>", ""},
		{"remove missing letter", map[string]string{"driveLetter": "Z", "state": "absent"}, "", "nothing to remove"},
		{"remove missing number", map[string]string{"diskNumber": "1", "partitionNumber": "7", "state": "absent"}, "", "nothing to remove"},
		{"unprotect flags on the Windows partition is fine", map[string]string{"driveLetter": "C", "readOnly": "false", "hidden": "false"}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.inputs)
			f := machine()
			before := slices.Clone(f.parts)

			var out bytes.Buffer
			task.Out = &out
			r := &task.Run{CheckOnly: true}
			if err := run(r, f); err != nil {
				t.Fatalf("checkOnly: %v", err)
			}
			if len(f.calls) > 0 || !slices.EqualFunc(before, f.parts, samePart) {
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

			f.calls = nil
			r = &task.Run{}
			if err := run(r, f); err != nil || r.Changed || len(f.calls) > 0 {
				t.Errorf("second run: %v, changed %v, calls %q", err, r.Changed, f.calls)
			}
		})
	}
}

func samePart(a, b partition) bool {
	return a.DiskNumber == b.DiskNumber && a.PartitionNumber == b.PartitionNumber && a.DriveLetter == b.DriveLetter && a.Size == b.Size &&
		a.IsActive == b.IsActive && a.IsHidden == b.IsHidden && a.IsReadOnly == b.IsReadOnly && a.IsOffline == b.IsOffline
}

// TestRefused: protected partitions and impossible requests fail before any change, also in checkOnly.
func TestRefused(t *testing.T) {
	tests := []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"remove the Windows partition", map[string]string{"driveLetter": "C", "state": "absent"}, "partition 3 of disk 0 (C:) is the boot partition, holding Windows; this task never removes it"},
		{"remove the system partition", map[string]string{"diskNumber": "0", "partitionNumber": "1", "state": "absent"}, "is the system partition Windows starts from"},
		{"remove the agent's partition", map[string]string{"driveLetter": "D", "state": "absent"}, `is holding the agent's folder D:\agent; this task never removes it`},
		{"shrink the Windows partition", map[string]string{"driveLetter": "C", "partitionSize": "5GiB"}, "never lets it shrink"},
		{"shrink the agent's partition", map[string]string{"driveLetter": "D", "partitionSize": "1GiB"}, "never lets it shrink"},
		{"hide the Windows partition", map[string]string{"driveLetter": "C", "hidden": "true"}, "never lets it hide"},
		{"take the agent's partition offline", map[string]string{"driveLetter": "D", "offline": "true"}, "never lets it take offline"},
		{"make the Windows partition read-only", map[string]string{"driveLetter": "C", "readOnly": "true"}, "never lets it make read-only"},
		{"reletter the Windows partition", map[string]string{"diskNumber": "0", "partitionNumber": "3", "driveLetter": "W"}, "never lets it change its drive letter"},
		{"letter taken", map[string]string{"diskNumber": "1", "partitionNumber": "2", "driveLetter": "F"}, "partition 1 of disk 2 (F:) already has that letter"},
		{"letter on another disk", map[string]string{"driveLetter": "E", "diskNumber": "2"}, "the input driveLetter is E, which is partition 2 of disk 1 (E:), not a partition of disk 2"},
		{"missing disk", map[string]string{"driveLetter": "G", "diskNumber": "9", "partitionSize": "1GiB"}, "the input diskNumber is 9, but this machine has no disk 9"},
		{"missing partition number", map[string]string{"diskNumber": "1", "partitionNumber": "7"}, "disk 1 has no partition 7; to create one"},
		{"create without disk", map[string]string{"driveLetter": "G", "partitionSize": "1GiB"}, "give the input diskNumber to create one"},
		{"create without size", map[string]string{"driveLetter": "G", "diskNumber": "1"}, "the input partitionSize is required to create a partition"},
		{"create on raw", map[string]string{"driveLetter": "G", "diskNumber": "3", "partitionSize": "1GiB"}, "disk 3 is not initialized"},
		{"create on offline", map[string]string{"driveLetter": "G", "diskNumber": "4", "partitionSize": "1GiB"}, "disk 4 is offline"},
		{"gpt type on mbr", map[string]string{"driveLetter": "G", "diskNumber": "2", "partitionSize": "1GiB", "gptType": "basic_data"}, "the input gptType is for GPT disks, but disk 2 is MBR"},
		{"mbr type on gpt", map[string]string{"driveLetter": "G", "diskNumber": "1", "partitionSize": "1GiB", "mbrType": "ifs"}, "the input mbrType is for MBR disks"},
		{"active on gpt", map[string]string{"driveLetter": "E", "active": "true"}, "only partitions of MBR disks can be active"},
		{"active on the system disk", map[string]string{"driveLetter": "G", "diskNumber": "0", "partitionSize": "1GiB", "active": "true"}, "the input active is true, but disk 0 is GPT"},
		{"other gpt type", map[string]string{"driveLetter": "E", "gptType": "microsoft_reserved"}, "does not change the type of a partition"},
		{"other mbr type", map[string]string{"driveLetter": "F", "mbrType": "fat32"}, "has the MBR type 7, not 12 (FAT32)"},
		{"size over the maximum", map[string]string{"driveLetter": "E", "partitionSize": "30GiB"}, "can only be resized to between 1073741824 and 21474836480 bytes"},
		{"size under the minimum", map[string]string{"driveLetter": "E", "partitionSize": "100MiB"}, "can only be resized to between"},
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

// TestGuardedTypes: recovery, MSR and EFI partitions have no access path and are not flagged system or
// boot, yet are never removed, shrunk, hidden or relettered.
func TestGuardedTypes(t *testing.T) {
	extra := []partition{
		{DiskNumber: 0, PartitionNumber: 2, Size: 16 * mib, Offset: 1 * mib, GptType: "{E3C9E316-0B5C-4DB8-817D-F92DF00215AE}"},
		{DiskNumber: 0, PartitionNumber: 5, Size: 600 * mib, Offset: 2 * mib, GptType: "{de94bba4-06d1-4d40-a16a-bfd50179d6ac}"},
		{DiskNumber: 1, PartitionNumber: 3, Size: 100 * mib, Offset: 3 * mib, GptType: "{c12a7328-f81f-11d2-ba4b-00a0c93ec93b}"},
		{DiskNumber: 2, PartitionNumber: 2, Size: 500 * mib, Offset: 4 * mib, MbrType: 0x27},
		{DiskNumber: 2, PartitionNumber: 3, Size: 100 * mib, Offset: 5 * mib, MbrType: 0xEF},
	}
	for _, p := range extra {
		for _, in := range []map[string]string{
			{"state": "absent"},
			{"partitionSize": "1MiB"},
			{"hidden": "true"},
			{"driveLetter": "W"},
		} {
			in["diskNumber"], in["partitionNumber"] = fmt.Sprint(p.DiskNumber), fmt.Sprint(p.PartitionNumber)
			setInputs(t, in)
			for _, checkOnly := range []bool{true, false} {
				task.Out = &bytes.Buffer{}
				f := machine()
				f.parts = append(f.parts, p)
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, f)
				if err == nil || !strings.Contains(err.Error(), "partition; this task never") || r.Changed || len(f.calls) > 0 {
					t.Errorf("%s %v checkOnly %v: err %v, changed %v, calls %q", name(p), in, checkOnly, err, r.Changed, f.calls)
				}
			}
		}
	}
}

// TestActiveOnBootMBR: an MBR system disk never gets another active partition.
func TestActiveOnBootMBR(t *testing.T) {
	task.Out = &bytes.Buffer{}
	f := machine()
	f.disks[2].IsSystem = true
	for _, in := range []map[string]string{{"driveLetter": "F", "active": "true"}, {"driveLetter": "G", "diskNumber": "2", "partitionSize": "1GiB", "active": "true"}} {
		setInputs(t, in)
		r := &task.Run{}
		if err := run(r, f); err == nil || !strings.Contains(err.Error(), "system or boot disk") || len(f.calls) > 0 {
			t.Errorf("%v: err %v calls %q", in, err, f.calls)
		}
	}
}

func TestErrors(t *testing.T) {
	task.Out = &bytes.Buffer{}
	for _, in := range []map[string]string{
		{"driveLetter": "E", "partitionSize": "12GiB"},
		{"driveLetter": "E", "state": "absent"},
		{"driveLetter": "G", "diskNumber": "1", "partitionSize": "1GiB"},
	} {
		setInputs(t, in)
		f := machine()
		f.notAdmin = true
		r := &task.Run{}
		if err := run(r, f); err == nil || !strings.Contains(err.Error(), "needs an agent running as administrator") || r.Changed || len(f.calls) > 0 {
			t.Errorf("%v not admin: %v, changed %v, calls %q", in, err, r.Changed, f.calls)
		}
		if err := run(&task.Run{CheckOnly: true}, f); err != nil {
			t.Errorf("%v not admin, checkOnly: %v", in, err)
		}
		f.notAdmin = false
		f.changeErr = errors.New("partition 2 of disk 1 is no longer the partition this task checked; run the task again")
		r = &task.Run{}
		if err := run(r, f); err == nil || !strings.Contains(err.Error(), "no longer the partition") || !r.Changed {
			t.Errorf("%v change error: %v, changed %v", in, err, r.Changed)
		}
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]uint64{"1": 1, "4096": 4096, "1b": 1, "1KB": 1000, "1kib": 1024, "2 MiB": 2 * mib, "3GB": 3e9, "1TiB": 1 << 40, "5 tb": 5e12} {
		if got, max, err := parseSize(in); err != nil || max || got != want {
			t.Errorf("%q: %d %v %v, want %d", in, got, max, err, want)
		}
	}
	for _, in := range []string{"max", "MAX", "-1"} {
		if _, max, err := parseSize(in); err != nil || !max {
			t.Errorf("%q: max %v %v", in, max, err)
		}
	}
	for _, in := range []string{"0", "0GB", "GB", "1.5GB", "-2", "1  GB", "1PB", "1 G", "99999999999999999999", "16777216TiB", "1e9", " 1"} {
		if _, _, err := parseSize(in); err == nil || !strings.Contains(err.Error(), "the input partitionSize") {
			t.Errorf("%q: %v", in, err)
		}
	}
}
