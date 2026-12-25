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

// fake is a machine's volumes. Changes update them, so a second run sees the first run's result.
type fake struct {
	vols      []volume
	prot      map[string]string
	notAdmin  bool
	changeErr error
	calls     []string
	reads     int
}

func (f *fake) Volumes() ([]volume, error)            { f.reads++; return slices.Clone(f.vols), nil }
func (f *fake) Protected() (map[string]string, error) { return f.prot, nil }
func (f *fake) Elevated() bool                        { return !f.notAdmin }

func (f *fake) Format(v volume, o formatting) error {
	f.calls = append(f.calls, fmt.Sprintf("format %s %s %q unit %d frs %v compress %v integrity %v full %v force %v",
		name(v), o.FileSystem, o.Label, o.AllocationUnitSize, o.LargeFrs, o.Compress, o.IntegrityStreams, o.Full, o.Force))
	if f.changeErr != nil {
		return f.changeErr
	}
	i := f.find(v)
	f.vols[i].FileSystem, f.vols[i].Label = o.FileSystem, o.Label
	if o.FileSystem == "FAT" || o.FileSystem == "FAT32" {
		f.vols[i].Label = strings.ToUpper(o.Label)
	}
	f.vols[i].AllocationUnitSize = o.AllocationUnitSize
	if o.AllocationUnitSize == 0 {
		f.vols[i].AllocationUnitSize = 4096
	}
	return nil
}

func (f *fake) SetLabel(v volume, label string) error {
	f.calls = append(f.calls, fmt.Sprintf("label %s %q", name(v), label))
	if f.changeErr != nil {
		return f.changeErr
	}
	f.vols[f.find(v)].Label = label
	return nil
}

func (f *fake) find(v volume) int {
	return slices.IndexFunc(f.vols, func(o volume) bool { return o.Path == v.Path })
}

func guid(c byte) string {
	return `\\?\Volume{` + strings.Repeat(string(c), 8) + `-0000-0000-0000-000000000000}\`
}

func machine() *fake {
	return &fake{
		vols: []volume{
			{Path: guid('c'), DriveLetter: "C", Label: "Windows", FileSystem: "NTFS", AllocationUnitSize: 4096, HasPartition: true, IsBoot: true},
			{Path: guid('a'), Label: "", FileSystem: "FAT32", AllocationUnitSize: 4096, HasPartition: true, IsSystem: true},
			{Path: guid('d'), DriveLetter: "D", Label: "Agent", FileSystem: "NTFS", AllocationUnitSize: 4096, HasPartition: true},
			{Path: guid('e'), DriveLetter: "E", Label: "", FileSystem: "", HasPartition: true, DiskNumber: 1, PartitionNumber: 2},
			{Path: guid('f'), DriveLetter: "F", Label: "Data", FileSystem: "NTFS", AllocationUnitSize: 4096, HasPartition: true},
			{Path: guid('b'), Label: "NoLetter", FileSystem: "RAW", HasPartition: true},
			{Path: guid('1'), DriveLetter: "G", Label: "Twin", FileSystem: "NTFS", AllocationUnitSize: 4096},
			{Path: guid('2'), DriveLetter: "H", Label: "twin", FileSystem: "exFAT", AllocationUnitSize: 32768},
		},
		prot: map[string]string{strings.ToLower(guid('c')): `the Windows folder C:\Windows`, strings.ToLower(guid('d')): `the agent's folder D:\agent`},
	}
}

var allInputs = []string{"driveLetter", "path", "label", "fileSystem", "newLabel", "allocationUnitSize", "largeFrs", "compress", "integrityStreams", "full", "force"}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, k := range allInputs {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
}

func TestRun(t *testing.T) {
	no := "frs {false false} compress {false false} integrity {false false}"
	tests := []struct {
		name   string
		inputs map[string]string
		calls  string // of the first run; a second run must make none
		out    string
	}{
		{"raw to ntfs", map[string]string{"driveLetter": "e", "fileSystem": "ntfs", "newLabel": "Logs"}, `format E: NTFS "Logs" unit 0 ` + no + ` full false force false`,
			`Changing: format volume E: (now the file system none) as NTFS with the label "Logs"`},
		{"raw by path to refs with options", map[string]string{"path": strings.ToLower(guid('b')), "fileSystem": "refs", "integrityStreams": "true", "allocationUnitSize": "65536", "full": "true"},
			`format ` + guid('b') + ` ReFS "NoLetter" unit 65536 frs {false false} compress {false false} integrity {true true} full true force false`, "keeps"},
		{"raw by path without the last backslash", map[string]string{"path": strings.TrimSuffix(guid('b'), `\`), "fileSystem": "ntfs", "largeFrs": "true", "compress": "false"},
			`format ` + guid('b') + ` NTFS "NoLetter" unit 0 frs {true true} compress {false true} integrity {false false} full false force false`, ""},
		{"raw by label", map[string]string{"label": "noletter", "fileSystem": "fat32", "newLabel": "usb"}, `format ` + guid('b') + ` FAT32 "usb" unit 0 ` + no + ` full false force false`, ""},
		{"already ntfs", map[string]string{"driveLetter": "F", "fileSystem": "NTFS"}, "", "already has the file system NTFS"},
		{"already ntfs with force is left", map[string]string{"driveLetter": "F", "fileSystem": "ntfs", "force": "true", "full": "true"}, "", ""},
		{"already ntfs same unit", map[string]string{"driveLetter": "F", "fileSystem": "ntfs", "allocationUnitSize": "4096"}, "", ""},
		{"same label", map[string]string{"driveLetter": "F", "fileSystem": "ntfs", "newLabel": "Data"}, "", ""},
		{"relabel only", map[string]string{"driveLetter": "F", "fileSystem": "ntfs", "newLabel": "Backup"}, `label F: "Backup"`, `set the label of volume F: from "Data" to "Backup"`},
		{"relabel case on ntfs", map[string]string{"driveLetter": "F", "fileSystem": "ntfs", "newLabel": "DATA"}, `label F: "DATA"`, ""},
		{"other file system with force", map[string]string{"driveLetter": "F", "fileSystem": "refs", "force": "true"}, `format F: ReFS "Data" unit 0 ` + no + ` full false force true`, "erasing everything on it"},
		{"other unit with force", map[string]string{"driveLetter": "F", "fileSystem": "ntfs", "allocationUnitSize": "65536", "force": "true", "newLabel": "Big"},
			`format F: NTFS "Big" unit 65536 ` + no + ` full false force true`, "an allocation unit of 4096 bytes, not 65536"},
		{"to fat32 with force keeps a label that fits", map[string]string{"driveLetter": "F", "fileSystem": "fat32", "force": "true"}, `format F: FAT32 "Data" unit 0 ` + no + ` full false force true`, ""},
		{"fat label case", map[string]string{"driveLetter": "e", "fileSystem": "fat", "newLabel": "stick"}, `format E: FAT "stick" unit 0 ` + no + ` full false force false`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.inputs)
			f := machine()
			before := slices.Clone(f.vols)

			var out bytes.Buffer
			task.Out = &out
			r := &task.Run{CheckOnly: true}
			if err := run(r, f); err != nil {
				t.Fatalf("checkOnly: %v", err)
			}
			if len(f.calls) > 0 || !slices.Equal(before, f.vols) {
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
				t.Errorf("calls %q changed %v\nwant  %q", got, r.Changed, tt.calls)
			}
			if tt.out != "keeps" && !strings.Contains(out.String(), tt.out) {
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

// TestRefused: protected volumes, volumes that may hold data and missing volumes fail before any change,
// also with force and in checkOnly.
func TestRefused(t *testing.T) {
	tests := []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"the Windows volume", map[string]string{"driveLetter": "C", "fileSystem": "refs", "force": "true"}, "volume C: holds Windows; this task never formats it"},
		{"the Windows volume as it is", map[string]string{"driveLetter": "C", "fileSystem": "ntfs"}, "volume C: holds Windows"},
		{"the system partition", map[string]string{"path": guid('a'), "fileSystem": "fat32", "force": "true"}, "is the system partition Windows starts from"},
		{"the agent's volume", map[string]string{"label": "agent", "fileSystem": "refs", "force": "true"}, `volume D: holds the agent's folder D:\agent`},
		{"data without force", map[string]string{"driveLetter": "F", "fileSystem": "refs"}, "volume F: has the file system NTFS and may hold data; set force to true"},
		{"other unit without force", map[string]string{"driveLetter": "F", "fileSystem": "ntfs", "allocationUnitSize": "65536"}, "has an allocation unit of 4096 bytes, not 65536 and may hold data"},
		{"unknown file system without force", map[string]string{"driveLetter": "H", "fileSystem": "ntfs"}, "has the file system exFAT"},
		{"two labels", map[string]string{"label": "TWIN", "fileSystem": "ntfs"}, `the input label is "TWIN", but 2 volumes have it`},
		{"missing letter", map[string]string{"driveLetter": "Z", "fileSystem": "ntfs"}, "the input driveLetter is Z, but no volume"},
		{"missing path", map[string]string{"path": guid('9'), "fileSystem": "ntfs"}, "the input path is"},
		{"missing label", map[string]string{"label": "nope", "fileSystem": "ntfs"}, `the input label is "nope", but no volume`},
		{"new label on a volume to format", map[string]string{"label": "gone", "newLabel": "Data", "fileSystem": "refs", "force": "true"}, "F: has the new label but not the file system ReFS, so this task does not format it"},
		{"label is not a pattern", map[string]string{"label": "Da*", "fileSystem": "ntfs"}, "no volume of this machine has that label"},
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

func TestErrors(t *testing.T) {
	task.Out = &bytes.Buffer{}
	for _, in := range []map[string]string{
		{"driveLetter": "E", "fileSystem": "ntfs"},
		{"driveLetter": "F", "fileSystem": "ntfs", "newLabel": "x"},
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
		f.changeErr = errors.New("the file system of the volume changed since the task read it; run the task again")
		r = &task.Run{}
		if err := run(r, f); err == nil || !strings.Contains(err.Error(), "changed since the task read it") || !r.Changed {
			t.Errorf("%v change error: %v, changed %v", in, err, r.Changed)
		}
	}
}

func TestLabelError(t *testing.T) {
	for _, c := range []struct {
		fs, label string
		ok        bool
	}{
		{"NTFS", strings.Repeat("a", 32), true}, {"NTFS", strings.Repeat("a", 33), false}, {"NTFS", "My data.1", true},
		{"FAT32", "USB_STICK", true}, {"FAT32", "TWELVE_CHARS", false}, {"FAT", "A.B", false}, {"FAT32", "a+b", false},
		{"exFAT", strings.Repeat("é", 15), true}, {"exFAT", strings.Repeat("é", 16), false}, {"ReFS", `a\b`, false}, {"NTFS", "-x", false},
	} {
		if err := labelError(c.fs, c.label); (err == nil) != c.ok {
			t.Errorf("%s %q: %v", c.fs, c.label, err)
		}
	}
}

// TestBitLocked: the header of a BitLocker volume is told apart from a file system's boot sector.
func TestBitLocked(t *testing.T) {
	sector := func(oem string) []byte {
		return append([]byte{0xEB, 0x58, 0x90}, append([]byte(oem), make([]byte, 501)...)...)
	}
	for oem, want := range map[string]bool{"-FVE-FS-": true, "NTFS    ": false, "MSDOS5.0": false, "EXFAT   ": false, "\x00\x00\x00\x00\x00\x00\x00\x00": false} {
		if got := bitLocked(sector(oem)); got != want {
			t.Errorf("%q: %v, want %v", oem, got, want)
		}
	}
	if bitLocked([]byte("\xEB\x58\x90-FVE-F")) || bitLocked(nil) {
		t.Error("a short read counts as BitLocker")
	}
}
