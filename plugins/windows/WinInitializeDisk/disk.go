// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// disk is one disk as the Storage module reports it.
type disk struct {
	Number      int      `json:"number"`
	UniqueID    string   `json:"uniqueId"`
	Path        string   `json:"path"`
	Style       string   `json:"style"` // RAW, MBR or GPT
	Name        string   `json:"name"`
	Size        uint64   `json:"size"`
	IsSystem    bool     `json:"isSystem"`
	IsBoot      bool     `json:"isBoot"`
	IsOffline   bool     `json:"isOffline"`
	IsReadOnly  bool     `json:"isReadOnly"`
	AccessPaths []string `json:"accessPaths"` // of every partition on the disk, such as D:\ and \\?\Volume{...}\
}

// storage reads the disks and changes one. Change re-reads the disk and refuses it when its unique id or
// path differ from d's, or when it is the system or boot disk.
type storage interface {
	Disks() ([]disk, error)
	// Protected maps the volume GUID path, in lower case, of each folder the task must never touch, such as
	// the Windows folder and the agent's folders, to what it holds.
	Protected() (map[string]string, error)
	Elevated() bool
	Change(d disk, action, style string) error // action: online, offline, writable, clear or initialize
}

// want is the inputs, checked.
type want struct {
	number         int // -1 when the disk is picked another way
	uniqueID, path string
	style          string // GPT or MBR
	online, force  bool
}

// step is one change: its log text and the action Change takes.
type step struct{ what, action string }

func run(r *task.Run, s storage) error {
	w, err := inputs()
	if err != nil {
		return err
	}
	disks, err := s.Disks()
	if err != nil {
		return err
	}
	d, err := pick(w, disks)
	if err != nil {
		return err
	}
	task.Log("Disk %d (%s, %d bytes): partition style %s, %s%s", d.Number, d.Name, d.Size, d.Style,
		map[bool]string{true: "offline", false: "online"}[d.IsOffline], map[bool]string{true: ", read-only", false: ""}[d.IsReadOnly])
	task.SetOutput("diskNumber", strconv.Itoa(d.Number))
	switch {
	case d.IsSystem:
		return fmt.Errorf("disk %d is the system disk; this task never initializes it", d.Number)
	case d.IsBoot:
		return fmt.Errorf("disk %d is the boot disk; this task never initializes it", d.Number)
	}
	prot, err := s.Protected()
	if err != nil {
		return err
	}
	for _, p := range d.AccessPaths {
		if what, ok := prot[strings.ToLower(p)]; ok {
			return fmt.Errorf("disk %d holds %s; this task never initializes it", d.Number, what)
		}
	}
	steps, err := plan(w, d)
	if err != nil {
		return err
	}
	if len(steps) > 0 && !r.CheckOnly && !s.Elevated() {
		return errors.New("initializing a disk needs an agent running as administrator")
	}
	for _, st := range steps {
		if err := r.Change(st.what, func() error { return s.Change(d, st.action, w.style) }); err != nil {
			return err
		}
	}
	return nil
}

// plan lists the changes that bring d to w, in order: online, writable, erase, initialize, then the
// online state asked for.
func plan(w want, d disk) ([]step, error) {
	n := d.Number
	init := false
	switch {
	case strings.EqualFold(d.Style, w.style):
		task.Log("Disk %d already has the partition style %s", n, w.style)
	case strings.EqualFold(d.Style, "RAW"):
		init = true
	case !w.force:
		return nil, fmt.Errorf("disk %d is already initialized with the partition style %s, not %s; set force to true to erase every partition and all data on it and initialize it again", n, d.Style, w.style)
	default:
		init = true
	}
	var steps []step
	offline := d.IsOffline
	if init && offline {
		steps = append(steps, step{fmt.Sprintf("bring disk %d online", n), "online"})
		offline = false
	}
	if init && d.IsReadOnly {
		steps = append(steps, step{fmt.Sprintf("make disk %d writable", n), "writable"})
	}
	if init && !strings.EqualFold(d.Style, "RAW") {
		steps = append(steps, step{fmt.Sprintf("erase every partition and all data on disk %d (partition style %s)", n, d.Style), "clear"})
	}
	if init {
		steps = append(steps, step{fmt.Sprintf("initialize disk %d with the partition style %s", n, w.style), "initialize"})
	}
	if w.online && offline {
		steps = append(steps, step{fmt.Sprintf("bring disk %d online", n), "online"})
	}
	if !w.online && !offline {
		steps = append(steps, step{fmt.Sprintf("take disk %d offline", n), "offline"})
	}
	return steps, nil
}

// pick finds the disk the inputs name.
func pick(w want, disks []disk) (disk, error) {
	var hits []disk
	for _, d := range disks {
		switch {
		case w.number >= 0 && d.Number == w.number,
			w.uniqueID != "" && strings.EqualFold(d.UniqueID, w.uniqueID),
			w.path != "" && strings.EqualFold(d.Path, w.path):
			hits = append(hits, d)
		}
	}
	// Cloned virtual disks can share a unique id; erasing the first match could erase the wrong disk.
	switch {
	case len(hits) == 1:
		return hits[0], nil
	case len(hits) > 1:
		in, other := "path", "diskNumber"
		if w.uniqueID != "" {
			in, other = "uniqueid", "path"
		}
		return disk{}, fmt.Errorf("the input %s matches %d disks (%d and %d); pick the disk by %s instead", in, len(hits), hits[0].Number, hits[1].Number, other)
	case w.number >= 0:
		return disk{}, fmt.Errorf("the input diskNumber is %d, but this machine has no disk %d", w.number, w.number)
	case w.uniqueID != "":
		return disk{}, fmt.Errorf("the input uniqueid is %q, but no disk of this machine has that unique id", w.uniqueID)
	}
	return disk{}, fmt.Errorf("the input path is %q, but no disk of this machine has that path", w.path)
}

// inputs reads and checks every input before anything is read from the machine.
func inputs() (want, error) {
	w := want{number: -1}
	num, uid, path := task.Input("diskNumber"), task.Input("uniqueid"), task.Input("path")
	given := 0
	for _, v := range []string{num, uid, path} {
		if v != "" {
			given++
		}
	}
	if given != 1 {
		return w, errors.New("give exactly one of the inputs diskNumber, uniqueid and path to pick the disk")
	}
	if num != "" {
		n, err := strconv.ParseUint(num, 10, 16)
		if err != nil {
			return w, fmt.Errorf("the input diskNumber is %q; give a disk number, such as 1", num)
		}
		w.number = int(n)
	}
	if uid != "" {
		if err := check.Line("uniqueid", uid); err != nil {
			return w, err
		}
		if strings.HasPrefix(uid, "-") || len(uid) > 256 {
			return w, fmt.Errorf("the input uniqueid is %q; give the UniqueId Get-Disk shows, at most 256 characters, not starting with -", uid)
		}
		w.uniqueID = uid
	}
	if path != "" {
		if err := check.Line("path", path); err != nil {
			return w, err
		}
		if !strings.HasPrefix(path, `\\?\`) || len(path) < 5 || len(path) > 1024 || strings.ContainsAny(path, "\"'`") {
			return w, fmt.Errorf(`the input path is %q; give the Path Get-Disk shows, starting with \\?\`, path)
		}
		w.path = path
	}
	style, err := task.Choice("style", "gpt", "mbr")
	if err != nil {
		return w, err
	}
	w.style = strings.ToUpper(style)
	if w.style == "" {
		w.style = "GPT"
	}
	online, set, err := task.Bool("online")
	if err != nil {
		return w, err
	}
	w.online = online || !set
	if w.force, _, err = task.Bool("force"); err != nil {
		return w, err
	}
	return w, nil
}
