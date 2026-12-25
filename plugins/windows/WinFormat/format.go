// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// volume is one volume as the Storage module reports it, with the partition it is on.
type volume struct {
	Path               string `json:"path"`        // \\?\Volume{...}\
	DriveLetter        string `json:"driveLetter"` // empty when it has none
	Label              string `json:"label"`
	FileSystem         string `json:"fileSystem"` // NTFS, ReFS, exFAT, FAT32, FAT, or empty (RAW)
	Size               uint64 `json:"size"`
	AllocationUnitSize uint64 `json:"allocationUnitSize"` // 0 when Windows does not report it
	DriveType          string `json:"driveType"`
	HasPartition       bool   `json:"hasPartition"`
	DiskNumber         int    `json:"diskNumber"`
	PartitionNumber    int    `json:"partitionNumber"`
	IsSystem           bool   `json:"isSystem"` // its partition is the one the firmware starts Windows from
	IsBoot             bool   `json:"isBoot"`   // its partition holds Windows
}

// flag is an optional boolean input.
type flag struct{ value, set bool }

// formatting is what Format applies.
type formatting struct {
	FileSystem, Label                    string // FileSystem as Format-Volume names it; Label empty for none
	AllocationUnitSize                   uint64 // 0 for the size Windows picks
	LargeFrs, Compress, IntegrityStreams flag
	Full, Force                          bool
}

// storage reads the volumes and changes one. Format and SetLabel re-read the volume first and refuse it
// when it is gone, holds Windows or the system partition, or its file system is no longer v's.
type storage interface {
	Volumes() ([]volume, error)
	// Protected maps the volume GUID path, in lower case, of each folder the task must never touch, such as
	// the Windows folder and the agent's folders, to what it holds.
	Protected() (map[string]string, error)
	Elevated() bool
	Format(v volume, f formatting) error
	SetLabel(v volume, label string) error
}

// want is the inputs, checked.
type want struct {
	letter, path, label string // how the volume is picked: one is set
	formatting
	newLabel string // empty to keep the label
}

var volumePathRe = regexp.MustCompile(`(?i)^\\\\\?\\Volume\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\}\\?$`)

// fileSystems maps the fileSystem input to the name Format-Volume takes.
var fileSystems = map[string]string{"ntfs": "NTFS", "refs": "ReFS", "exfat": "exFAT", "fat32": "FAT32", "fat": "FAT"}

func run(r *task.Run, s storage) error {
	w, err := inputs()
	if err != nil {
		return err
	}
	vols, err := s.Volumes()
	if err != nil {
		return err
	}
	v, renamed, err := pick(w, vols)
	if err != nil {
		return err
	}
	fs := v.FileSystem
	if strings.EqualFold(fs, "RAW") {
		fs = ""
	}
	task.Log("Volume %s: file system %s, label %q, %d bytes, allocation unit %d bytes", name(v), orText(fs, "none (RAW)"), v.Label, v.Size, v.AllocationUnitSize)
	switch {
	case v.IsBoot:
		return fmt.Errorf("volume %s holds Windows; this task never formats it", name(v))
	case v.IsSystem:
		return fmt.Errorf("volume %s is the system partition Windows starts from; this task never formats it", name(v))
	}
	prot, err := s.Protected()
	if err != nil {
		return err
	}
	if what, ok := prot[strings.ToLower(v.Path)]; ok {
		return fmt.Errorf("volume %s holds %s; this task never formats it", name(v), what)
	}

	otherUnit := w.AllocationUnitSize > 0 && v.AllocationUnitSize > 0 && v.AllocationUnitSize != w.AllocationUnitSize
	if fs != "" && strings.EqualFold(fs, w.FileSystem) && !otherUnit {
		if w.newLabel == "" || sameLabel(w.FileSystem, v.Label, w.newLabel) {
			task.Log("Volume %s already has the file system %s", name(v), fs)
			return nil
		}
		if !r.CheckOnly && !s.Elevated() {
			return errors.New("setting a volume label needs an agent running as administrator")
		}
		return r.Change(fmt.Sprintf("set the label of volume %s from %q to %q", name(v), v.Label, w.newLabel), func() error { return s.SetLabel(v, w.newLabel) })
	}

	if renamed {
		return fmt.Errorf("the input label is %q, but no volume of this machine has that label; %s has the new label but not the file system %s, so this task does not format it", w.label, name(v), w.FileSystem)
	}
	why := fmt.Sprintf("the file system %s", orText(fs, "none"))
	if otherUnit {
		why = fmt.Sprintf("an allocation unit of %d bytes, not %d", v.AllocationUnitSize, w.AllocationUnitSize)
	}
	if fs != "" && !w.Force {
		return fmt.Errorf("volume %s has %s and may hold data; set force to true to format it as %s, which erases everything on it", name(v), why, w.FileSystem)
	}
	f := w.formatting
	switch {
	case w.newLabel != "":
		f.Label = w.newLabel
	case labelError(w.FileSystem, v.Label) == nil:
		f.Label = v.Label
	default:
		task.Log("The label %q does not fit %s, so the volume gets none", v.Label, w.FileSystem)
	}
	if !r.CheckOnly && !s.Elevated() {
		return errors.New("formatting a volume needs an agent running as administrator")
	}
	what := fmt.Sprintf("format volume %s (now %s) as %s with the label %q", name(v), why, w.FileSystem, f.Label)
	if fs != "" {
		what += ", erasing everything on it"
	}
	return r.Change(what, func() error { return s.Format(v, f) })
}

// pick finds the volume the inputs name. renamed is true when no volume has the label given but one has
// the new label: a run before relabeled it. Such a volume may only be relabeled, never formatted.
func pick(w want, vols []volume) (v volume, renamed bool, err error) {
	var found []volume
	for _, v := range vols {
		if w.letter != "" && strings.EqualFold(v.DriveLetter, w.letter) || w.path != "" && strings.EqualFold(v.Path, w.path) ||
			w.label != "" && strings.EqualFold(v.Label, w.label) {
			found = append(found, v)
		}
	}
	if len(found) == 0 && w.label != "" && w.newLabel != "" {
		// A run before may have given the volume its new label already.
		for _, v := range vols {
			if strings.EqualFold(v.Label, w.newLabel) {
				found = append(found, v)
			}
		}
		if len(found) == 1 {
			task.Log("No volume has the label %q; %s has the new label %q", w.label, name(found[0]), w.newLabel)
			return found[0], true, nil
		}
	}
	switch {
	case len(found) == 1:
		return found[0], false, nil
	case len(found) > 1:
		return volume{}, false, fmt.Errorf("the input label is %q, but %d volumes have it; pick one by driveLetter or path", w.label, len(found))
	case w.letter != "":
		return volume{}, false, fmt.Errorf("the input driveLetter is %s, but no volume of this machine has that letter", w.letter)
	case w.path != "":
		return volume{}, false, fmt.Errorf("the input path is %q, but no volume of this machine has that path", w.path)
	}
	return volume{}, false, fmt.Errorf("the input label is %q, but no volume of this machine has that label", w.label)
}

// inputs reads and checks every input before anything is read from the machine.
func inputs() (want, error) {
	var w want
	letter, path, label := task.Input("driveLetter"), task.Input("path"), task.Input("label")
	given := 0
	for _, v := range []string{letter, path, label} {
		if v != "" {
			given++
		}
	}
	if given != 1 {
		return w, errors.New("give exactly one of the inputs driveLetter, path and label to pick the volume")
	}
	if letter != "" {
		l := strings.TrimSuffix(letter, ":")
		if len(l) != 1 || !('A' <= l[0] && l[0] <= 'Z' || 'a' <= l[0] && l[0] <= 'z') {
			return w, fmt.Errorf("the input driveLetter is %q; give a drive letter, such as E or E:", letter)
		}
		w.letter = strings.ToUpper(l)
	}
	if path != "" {
		if !volumePathRe.MatchString(path) {
			return w, fmt.Errorf(`the input path is %q; give a volume GUID path as Get-Volume shows it, such as \\?\Volume{01234567-89ab-cdef-0123-456789abcdef}\`, path)
		}
		w.path = strings.TrimSuffix(path, `\`) + `\`
	}
	if label != "" {
		if err := check.Line("label", label); err != nil {
			return w, err
		}
		if strings.HasPrefix(label, "-") || utf8.RuneCountInString(label) > 32 {
			return w, fmt.Errorf("the input label is %q; give the label the volume has, at most 32 characters, not starting with -", label)
		}
		w.label = label
	}
	fs, err := task.Choice("fileSystem", "ntfs", "refs", "exfat", "fat32", "fat")
	if err != nil {
		return w, err
	}
	if fs == "" {
		return w, errors.New("the input fileSystem is required: ntfs, refs, exfat, fat32 or fat")
	}
	w.FileSystem = fileSystems[fs]
	if w.newLabel = task.Input("newLabel"); w.newLabel != "" {
		if err := labelError(w.FileSystem, w.newLabel); err != nil {
			return w, fmt.Errorf("the input newLabel is %q; %v", w.newLabel, err)
		}
	}
	if v := task.Input("allocationUnitSize"); v != "" {
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil || n < 512 || n > 32<<20 || n&(n-1) != 0 {
			return w, fmt.Errorf("the input allocationUnitSize is %q; give a power of two from 512 to 33554432 bytes, such as 4096", v)
		}
		w.AllocationUnitSize = n
	}
	for _, f := range []struct {
		name string
		to   *flag
	}{{"largeFrs", &w.LargeFrs}, {"compress", &w.Compress}, {"integrityStreams", &w.IntegrityStreams}} {
		if f.to.value, f.to.set, err = task.Bool(f.name); err != nil {
			return w, err
		}
	}
	if w.Full, _, err = task.Bool("full"); err != nil {
		return w, err
	}
	if w.Force, _, err = task.Bool("force"); err != nil {
		return w, err
	}
	switch {
	case w.LargeFrs.value && w.FileSystem != "NTFS":
		return w, fmt.Errorf("the input largeFrs is true, but large file records are for NTFS, not %s", w.FileSystem)
	case w.Compress.value && w.FileSystem != "NTFS":
		return w, fmt.Errorf("the input compress is true, but compression is for NTFS, not %s", w.FileSystem)
	case w.IntegrityStreams.set && w.FileSystem != "ReFS":
		return w, fmt.Errorf("the input integrityStreams is for ReFS, not %s; leave it empty", w.FileSystem)
	}
	return w, nil
}

// labelError says why label does not fit the file system fs, or returns nil.
func labelError(fs, label string) error {
	max, bad := 32, `*?/\|:<>"`
	switch fs {
	case "FAT", "FAT32":
		max, bad = 11, `*?/\|:<>".,;+=[]`
	case "exFAT":
		max = 15
	}
	switch {
	case check.Line("newLabel", label) != nil:
		return errors.New("a label cannot hold a new line or another control character")
	case strings.HasPrefix(label, "-"):
		return errors.New("a label here cannot start with -")
	case utf8.RuneCountInString(label) > max:
		return fmt.Errorf("a %s label holds at most %d characters", fs, max)
	case strings.ContainsAny(label, bad):
		return fmt.Errorf("a %s label cannot hold any of %s", fs, bad)
	}
	return nil
}

// sameLabel compares labels as fs stores them: FAT and FAT32 keep labels in upper case.
func sameLabel(fs, a, b string) bool {
	if fs == "FAT" || fs == "FAT32" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// bitLocked says whether sector, the first sector of a volume, is a BitLocker header: it has -FVE-FS-
// where a file system has its name.
func bitLocked(sector []byte) bool { return len(sector) >= 11 && string(sector[3:11]) == "-FVE-FS-" }

func name(v volume) string {
	if v.DriveLetter != "" {
		return v.DriveLetter + ":"
	}
	return v.Path
}

func orText(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
