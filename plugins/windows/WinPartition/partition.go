// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// disk is one disk as the Storage module reports it.
type disk struct {
	Number     int    `json:"number"`
	UniqueID   string `json:"uniqueId"`
	Style      string `json:"style"` // RAW, MBR or GPT
	IsSystem   bool   `json:"isSystem"`
	IsBoot     bool   `json:"isBoot"`
	IsOffline  bool   `json:"isOffline"`
	IsReadOnly bool   `json:"isReadOnly"`
}

// partition is one partition as the Storage module reports it.
type partition struct {
	DiskNumber      int      `json:"diskNumber"`
	PartitionNumber int      `json:"partitionNumber"`
	DriveLetter     string   `json:"driveLetter"` // empty when it has none
	AccessPaths     []string `json:"accessPaths"` // such as E:\ and \\?\Volume{...}\
	Offset          uint64   `json:"offset"`
	Size            uint64   `json:"size"`
	GptType         string   `json:"gptType"` // such as {ebd0a0a2-...}, on GPT disks
	MbrType         int      `json:"mbrType"` // on MBR disks
	IsActive        bool     `json:"isActive"`
	IsHidden        bool     `json:"isHidden"`
	IsReadOnly      bool     `json:"isReadOnly"`
	IsOffline       bool     `json:"isOffline"`
	IsSystem        bool     `json:"isSystem"` // the partition the firmware starts Windows from
	IsBoot          bool     `json:"isBoot"`   // the partition holding Windows
}

// newPartition is what Create makes. Size 0 means all the free space.
type newPartition struct {
	Disk             disk
	Letter           string
	Size             uint64
	GptType, MbrType string // MbrType as New-Partition names it, such as IFS
	Active, Hidden   bool
}

// storage reads and changes the partitions. Change and Create re-read the disk and partition first and
// refuse them when the disk's unique id or the partition's offset differ from what was read.
type storage interface {
	List() ([]disk, []partition, error)
	SupportedSize(p partition) (min, max uint64, err error)
	// Protected maps the volume GUID path, in lower case, of each folder the task must never touch, such as
	// the Windows folder and the agent's folders, to what it holds.
	Protected() (map[string]string, error)
	Elevated() bool
	Create(n newPartition) (partition, error)
	// Change takes action remove, resize (value a uint64 size), letter (a string) or active, hidden,
	// readOnly, offline (a bool).
	Change(d disk, p partition, action string, value any) error
}

// tolerance is how far a size may be off and still count as the size asked for: Windows rounds a new or
// resized partition to its alignment.
const tolerance = 1 << 20

// gptTypes are the GPT type names the task takes, as GUIDs.
var gptTypes = map[string]string{
	"basic_data":         "{ebd0a0a2-b9e5-4433-87c0-68b6b72699c7}",
	"system_partition":   "{c12a7328-f81f-11d2-ba4b-00a0c93ec93b}",
	"microsoft_reserved": "{e3c9e316-0b5c-4db8-817d-f92df00215ae}",
	"microsoft_recovery": "{de94bba4-06d1-4d40-a16a-bfd50179d6ac}",
}

// mbrTypes are the MBR type names the task takes: the name New-Partition takes and the type byte.
var mbrTypes = map[string]struct {
	name string
	code int
}{"fat12": {"FAT12", 1}, "fat16": {"FAT16", 4}, "extended": {"Extended", 5}, "huge": {"Huge", 6}, "ifs": {"IFS", 7}, "fat32": {"FAT32", 12}}

var guidRe = regexp.MustCompile(`^\{?([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})\}?$`)

// flag is an optional boolean input.
type flag struct{ value, set bool }

// want is the inputs, checked.
type want struct {
	letter                            string // upper case, without the colon
	disk, number                      int    // -1 when not given
	size                              uint64
	sizeSet, sizeMax                  bool
	readOnly, active, hidden, offline flag
	mbrType, gptType                  string // the input's key in mbrTypes; a GUID in braces, lower case
	absent                            bool
}

func run(r *task.Run, s storage) error {
	w, err := inputs()
	if err != nil {
		return err
	}
	disks, parts, err := s.List()
	if err != nil {
		return err
	}
	var d disk
	if w.disk >= 0 {
		i := slices.IndexFunc(disks, func(d disk) bool { return d.Number == w.disk })
		if i < 0 {
			return fmt.Errorf("the input diskNumber is %d, but this machine has no disk %d", w.disk, w.disk)
		}
		d = disks[i]
	}
	p, found, err := find(w, parts)
	if err != nil {
		return err
	}
	if !found {
		if w.absent {
			task.Log("There is no such partition; nothing to remove")
			return nil
		}
		return create(r, s, w, d, parts)
	}
	if i := slices.IndexFunc(disks, func(d disk) bool { return d.Number == p.DiskNumber }); i >= 0 {
		d = disks[i]
	}
	task.Log("Found %s: %d bytes at offset %d%s", name(p), p.Size, p.Offset, flags(p))
	task.SetOutput("partitionNumber", strconv.Itoa(p.PartitionNumber))
	prot, err := s.Protected()
	if err != nil {
		return err
	}
	guard := guarded(p, prot)
	if w.absent {
		if guard != "" {
			return fmt.Errorf("%s is %s; this task never removes it", name(p), guard)
		}
		if !r.CheckOnly && !s.Elevated() {
			return errors.New("removing a partition needs an agent running as administrator")
		}
		return r.Change(fmt.Sprintf("remove %s and all data on it", name(p)), func() error { return s.Change(d, p, "remove", nil) })
	}
	return update(r, s, w, d, p, parts, guard)
}

// find returns the partition the inputs name: by number when partitionNumber is given, else by drive letter.
func find(w want, parts []partition) (partition, bool, error) {
	if w.number > 0 {
		i := slices.IndexFunc(parts, func(p partition) bool { return p.DiskNumber == w.disk && p.PartitionNumber == w.number })
		switch {
		case i >= 0:
			return parts[i], true, nil
		case w.absent:
			return partition{}, false, nil
		}
		return partition{}, false, fmt.Errorf("the input partitionNumber is %d, but disk %d has no partition %d; to create one, leave partitionNumber empty and give driveLetter, as Windows numbers a new partition itself", w.number, w.disk, w.number)
	}
	i := slices.IndexFunc(parts, func(p partition) bool { return strings.EqualFold(p.DriveLetter, w.letter) })
	if i < 0 {
		return partition{}, false, nil
	}
	if p := parts[i]; w.disk >= 0 && p.DiskNumber != w.disk {
		return p, false, fmt.Errorf("the input driveLetter is %s, which is %s, not a partition of disk %d", w.letter, name(p), w.disk)
	}
	return parts[i], true, nil
}

// guarded says why p must never be removed, shrunk, hidden, taken offline, made read-only or given another
// letter, or "" when nothing protects it.
func guarded(p partition, prot map[string]string) string {
	switch {
	case p.IsBoot:
		return "the boot partition, holding Windows"
	case p.IsSystem:
		return "the system partition Windows starts from"
	// These have no access path and are not flagged system or boot, yet Windows needs them to start or recover.
	case strings.EqualFold(p.GptType, gptTypes["system_partition"]) || p.MbrType == 0xEF:
		return "an EFI system partition"
	case strings.EqualFold(p.GptType, gptTypes["microsoft_recovery"]) || p.MbrType == 0x27:
		return "a recovery partition"
	case strings.EqualFold(p.GptType, gptTypes["microsoft_reserved"]):
		return "the Microsoft reserved partition"
	}
	for _, a := range p.AccessPaths {
		if what, ok := prot[strings.ToLower(a)]; ok {
			return "holding " + what
		}
	}
	return ""
}

func create(r *task.Run, s storage, w want, d disk, parts []partition) error {
	if w.disk < 0 {
		return fmt.Errorf("no partition has the drive letter %s; give the input diskNumber to create one", w.letter)
	}
	n := newPartition{Disk: d, Letter: w.letter, Hidden: w.hidden.value, Active: w.active.value}
	switch {
	case strings.EqualFold(d.Style, "RAW"):
		return fmt.Errorf("disk %d is not initialized; initialize it first, such as with WinInitializeDisk", d.Number)
	case d.IsOffline:
		return fmt.Errorf("disk %d is offline; bring it online first, such as with WinInitializeDisk", d.Number)
	case d.IsReadOnly:
		return fmt.Errorf("disk %d is read-only; make it writable first", d.Number)
	case !w.sizeSet:
		return fmt.Errorf("the input partitionSize is required to create a partition; no partition has the drive letter %s", w.letter)
	}
	if err := typesFit(w, d); err != nil {
		return err
	}
	if w.active.value && (d.IsSystem || d.IsBoot) {
		return fmt.Errorf("the input active is true, but disk %d is the system or boot disk; marking another partition active there would stop Windows from starting", d.Number)
	}
	if w.gptType != "" {
		n.GptType = w.gptType
	}
	if w.mbrType != "" {
		n.MbrType = mbrTypes[w.mbrType].name
	}
	what := fmt.Sprintf("create a partition of %s on disk %d with the drive letter %s", sizeText(w), d.Number, w.letter)
	if !w.sizeMax {
		n.Size = w.size
	}
	if !r.CheckOnly && !s.Elevated() {
		return errors.New("creating a partition needs an agent running as administrator")
	}
	var made partition
	if err := r.Change(what, func() (err error) { made, err = s.Create(n); return err }); err != nil {
		return err
	}
	if !r.CheckOnly {
		task.Log("Created %s: %d bytes at offset %d", name(made), made.Size, made.Offset)
		task.SetOutput("partitionNumber", strconv.Itoa(made.PartitionNumber))
	}
	for _, f := range []struct {
		on     flag
		action string
		what   string
	}{{w.readOnly, "readOnly", "make the new partition read-only"}, {w.offline, "offline", "take the new partition offline"}} {
		if f.on.value {
			if err := r.Change(f.what, func() error { return s.Change(d, made, f.action, true) }); err != nil {
				return err
			}
		}
	}
	return nil
}

// typesFit fails when a type input does not fit the disk's partition style.
func typesFit(w want, d disk) error {
	gpt := strings.EqualFold(d.Style, "GPT")
	switch {
	case w.gptType != "" && !gpt:
		return fmt.Errorf("the input gptType is for GPT disks, but disk %d is %s", d.Number, d.Style)
	case w.mbrType != "" && gpt:
		return fmt.Errorf("the input mbrType is for MBR disks, but disk %d is GPT", d.Number)
	case w.active.value && gpt:
		return fmt.Errorf("the input active is true, but disk %d is GPT; only partitions of MBR disks can be active", d.Number)
	}
	return nil
}

type step struct {
	what, action string
	value        any
}

func update(r *task.Run, s storage, w want, d disk, p partition, parts []partition, guard string) error {
	if err := typesFit(w, d); err != nil {
		return err
	}
	refuse := func(what string) error {
		return fmt.Errorf("%s is %s; this task never lets it %s", name(p), guard, what)
	}
	if w.gptType != "" && !strings.EqualFold(p.GptType, w.gptType) {
		return fmt.Errorf("%s has the GPT type %s, not %s; this task does not change the type of a partition: remove it and create it again", name(p), p.GptType, w.gptType)
	}
	if m := mbrTypes[w.mbrType]; w.mbrType != "" && p.MbrType != m.code {
		return fmt.Errorf("%s has the MBR type %d, not %d (%s); this task does not change the type of a partition: remove it and create it again", name(p), p.MbrType, m.code, m.name)
	}
	var steps []step
	if w.letter != "" && !strings.EqualFold(p.DriveLetter, w.letter) {
		if guard != "" {
			return refuse("change its drive letter")
		}
		if i := slices.IndexFunc(parts, func(o partition) bool { return strings.EqualFold(o.DriveLetter, w.letter) }); i >= 0 {
			return fmt.Errorf("the input driveLetter is %s, but %s already has that letter", w.letter, name(parts[i]))
		}
		steps = append(steps, step{fmt.Sprintf("give %s the drive letter %s", name(p), w.letter), "letter", w.letter})
	}
	if w.sizeSet {
		target := w.size
		var min, max uint64
		read := func() (err error) { min, max, err = s.SupportedSize(p); return err }
		if w.sizeMax {
			if err := read(); err != nil {
				return err
			}
			target = max
		}
		if diff(target, p.Size) >= tolerance {
			if target < p.Size && guard != "" {
				return refuse("shrink")
			}
			if !w.sizeMax {
				if err := read(); err != nil {
					return err
				}
			}
			if target < min || target > max {
				return fmt.Errorf("the input partitionSize asks for %d bytes, but %s can only be resized to between %d and %d bytes", target, name(p), min, max)
			}
			steps = append(steps, step{fmt.Sprintf("resize %s from %d to %d bytes", name(p), p.Size, target), "resize", target})
		}
	}
	if w.active.set && !strings.EqualFold(d.Style, "GPT") && p.IsActive != w.active.value {
		if d.IsSystem || d.IsBoot {
			return fmt.Errorf("disk %d is the system or boot disk; this task never changes which of its partitions is active", d.Number)
		}
		steps = append(steps, step{fmt.Sprintf("mark %s %s", name(p), map[bool]string{true: "active", false: "not active"}[w.active.value]), "active", w.active.value})
	}
	for _, f := range []struct {
		in      flag
		cur     bool
		action  string
		on, off string
	}{
		{w.hidden, p.IsHidden, "hidden", "hide", "unhide"},
		{w.readOnly, p.IsReadOnly, "readOnly", "make read-only", "make writable"},
		{w.offline, p.IsOffline, "offline", "take offline", "bring online"},
	} {
		if !f.in.set || f.in.value == f.cur {
			continue
		}
		verb := f.off
		if f.in.value {
			verb = f.on
			if guard != "" {
				return refuse(verb)
			}
		}
		steps = append(steps, step{fmt.Sprintf("%s %s", verb, name(p)), f.action, f.in.value})
	}
	if len(steps) > 0 && !r.CheckOnly && !s.Elevated() {
		return errors.New("changing a partition needs an agent running as administrator")
	}
	for _, st := range steps {
		if err := r.Change(st.what, func() error { return s.Change(d, p, st.action, st.value) }); err != nil {
			return err
		}
	}
	return nil
}

// inputs reads and checks every input before anything is read from the machine.
func inputs() (want, error) {
	w := want{disk: -1, number: -1}
	var err error
	if v := task.Input("driveLetter"); v != "" {
		l := strings.TrimSuffix(v, ":")
		if len(l) != 1 || !('A' <= l[0] && l[0] <= 'Z' || 'a' <= l[0] && l[0] <= 'z') {
			return w, fmt.Errorf("the input driveLetter is %q; give a drive letter, such as E or E:", v)
		}
		w.letter = strings.ToUpper(l)
	}
	if w.disk, err = number("diskNumber", 0); err != nil {
		return w, err
	}
	if w.number, err = number("partitionNumber", 1); err != nil {
		return w, err
	}
	if v := task.Input("partitionSize"); v != "" {
		if w.size, w.sizeMax, err = parseSize(v); err != nil {
			return w, err
		}
		w.sizeSet = true
	}
	for _, f := range []struct {
		name string
		to   *flag
	}{{"readOnly", &w.readOnly}, {"active", &w.active}, {"hidden", &w.hidden}, {"offline", &w.offline}} {
		if f.to.value, f.to.set, err = task.Bool(f.name); err != nil {
			return w, err
		}
	}
	if w.mbrType, err = task.Choice("mbrType", "fat12", "fat16", "extended", "huge", "ifs", "fat32"); err != nil {
		return w, err
	}
	if v := task.Input("gptType"); v != "" {
		if g, ok := gptTypes[strings.ToLower(v)]; ok {
			w.gptType = g
		} else if m := guidRe.FindStringSubmatch(v); m != nil {
			w.gptType = "{" + strings.ToLower(m[1]) + "}"
		} else {
			return w, fmt.Errorf("the input gptType is %q; give basic_data, system_partition, microsoft_reserved, microsoft_recovery or a type GUID", v)
		}
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return w, err
	}
	w.absent = state == "absent"
	switch {
	case w.number > 0 && w.disk < 0:
		return w, errors.New("the input partitionNumber needs the input diskNumber too")
	case w.number < 0 && w.letter == "":
		return w, errors.New("give the input driveLetter, or diskNumber and partitionNumber, to name the partition")
	case w.gptType != "" && w.mbrType != "":
		return w, errors.New("give the input gptType or mbrType, not both: a disk is either GPT or MBR")
	case w.absent && (w.sizeSet || w.gptType != "" || w.mbrType != "" || w.readOnly.set || w.active.set || w.hidden.set || w.offline.set):
		return w, errors.New("the input state is absent; leave partitionSize, readOnly, active, hidden, offline, mbrType and gptType empty")
	}
	return w, nil
}

// number reads a whole number input from min to 65535, or -1 when it is empty.
func number(name string, min uint64) (int, error) {
	v := task.Input(name)
	if v == "" {
		return -1, nil
	}
	n, err := strconv.ParseUint(v, 10, 16)
	if err != nil || n < min {
		return 0, fmt.Errorf("the input %s is %q; give a whole number from %d", name, v, min)
	}
	return int(n), nil
}

var sizeUnits = map[string]uint64{"": 1, "b": 1, "kb": 1e3, "mb": 1e6, "gb": 1e9, "tb": 1e12,
	"kib": 1 << 10, "mib": 1 << 20, "gib": 1 << 30, "tib": 1 << 40}

// maxSizeInput keeps sizes well inside what JSON and PowerShell carry as whole numbers.
const maxSizeInput = 1 << 56

// parseSize reads a size such as 500MiB, 100 GB or 4096, or max or -1 for all the free space.
func parseSize(v string) (size uint64, max bool, err error) {
	l := strings.ToLower(v)
	if l == "max" || l == "-1" {
		return 0, true, nil
	}
	bad := fmt.Errorf("the input partitionSize is %q; give a whole number with an optional unit, such as 500MiB or 100GB, or max", v)
	i := strings.IndexFunc(l, func(r rune) bool { return r < '0' || r > '9' })
	if i < 0 {
		i = len(l)
	}
	n, err := strconv.ParseUint(l[:i], 10, 64)
	unit, ok := sizeUnits[strings.TrimPrefix(l[i:], " ")]
	if err != nil || !ok || n == 0 || n > math.MaxUint64/unit || n*unit > maxSizeInput {
		return 0, false, bad
	}
	return n * unit, false, nil
}

func sizeText(w want) string {
	if w.sizeMax {
		return "all the free space"
	}
	return fmt.Sprintf("%d bytes", w.size)
}

func diff(a, b uint64) uint64 {
	if a > b {
		return a - b
	}
	return b - a
}

func name(p partition) string {
	s := fmt.Sprintf("partition %d of disk %d", p.PartitionNumber, p.DiskNumber)
	if p.DriveLetter != "" {
		s += " (" + p.DriveLetter + ":)"
	}
	return s
}

func flags(p partition) string {
	var f []string
	for _, x := range []struct {
		on   bool
		text string
	}{{p.IsBoot, "boot"}, {p.IsSystem, "system"}, {p.IsActive, "active"}, {p.IsHidden, "hidden"}, {p.IsReadOnly, "read-only"}, {p.IsOffline, "offline"}} {
		if x.on {
			f = append(f, x.text)
		}
	}
	if len(f) == 0 {
		return ""
	}
	return ", " + strings.Join(f, ", ")
}
