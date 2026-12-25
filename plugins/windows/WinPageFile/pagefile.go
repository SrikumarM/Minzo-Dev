// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/ready"
)

// maxSize is the largest page file Windows accepts on x64, 16 TiB, in MiB.
const maxSize = 16 * 1024 * 1024

// pageFile is one drive's page file setting: its file name, such as C:\pagefile.sys, and its sizes
// in MiB, both 0 when Windows picks the size on that drive.
type pageFile struct {
	Name                     string
	InitialSize, MaximumSize int64
}

// settings is the machine's page file setup. While Automatic is on, Windows manages every drive and
// keeps no per-drive settings.
type settings struct {
	Automatic bool
	Files     []pageFile
}

// pager reads and writes the page file settings. Sizes are in MiB; name is a page file's full name.
type pager interface {
	Read() (settings, error)
	FixedDrive(drive string) (bool, error) // drive as "C:"
	SetAutomatic(on bool) error
	Create(name string, initial, maximum int64) error
	Update(name string, initial, maximum int64) error
	Remove(name string) error
	// Ready fails when the agent cannot make a change; it is checked before a change, so a refused step reports none.
	Ready() error
}

// want is the inputs, checked.
type want struct {
	automatic, automaticSet bool
	drive                   string // "C:", or empty with automatic true
	absent                  bool
	sizes                   bool // initialSize and maximumSize were given
	initial, maximum        int64
}

func run(r *task.Run, p pager) error {
	w, err := inputs()
	if err != nil {
		return err
	}
	if !w.absent && w.drive != "" {
		fixed, err := p.FixedDrive(w.drive)
		if err != nil {
			return err
		}
		if !fixed {
			return fmt.Errorf("the input drive is %s, which is not a fixed local disk of this machine; a page file needs one", w.drive)
		}
	}
	st, err := p.Read()
	if err != nil {
		return err
	}
	task.Log("Automatic page file management: %s", onOff(st.Automatic))
	for _, f := range st.Files {
		task.Log("Page file %s: %s", f.Name, size(f.InitialSize, f.MaximumSize))
	}
	if err := apply(r, p, w, st); err != nil {
		return err
	}
	restart := r.Changed && !r.CheckOnly
	if restart {
		task.Warning("A restart is needed for the new page file settings to take effect; this task does not restart the machine")
	} else if r.Changed {
		task.Log("A real run would need a restart afterwards")
	}
	task.SetOutput("restartNeeded", strconv.FormatBool(restart))
	return nil
}

func apply(r *task.Run, p pager, w want, st settings) error {
	if w.automatic {
		if st.Automatic {
			return nil
		}
		return ready.Change(r, "turn on automatic page file management for all drives", p.Ready, func() error { return p.SetAutomatic(true) })
	}
	if st.Automatic {
		if w.absent && !w.automaticSet {
			task.Warning(fmt.Sprintf("Windows manages the page file of every drive, so %s has no setting of its own to remove. Set automatic to false to manage the drives one by one", w.drive))
			return nil
		}
		task.Log("A drive's own page file setting needs automatic management turned off; it is on, so this run turns it off")
		if err := ready.Change(r, "turn off automatic page file management", p.Ready, func() error { return p.SetAutomatic(false) }); err != nil {
			return err
		}
		if r.CheckOnly {
			st = settings{} // while automatic is on there are no per-drive settings to compare with
		} else {
			// Windows may write a setting for the drive in use when automatic management goes off.
			var err error
			if st, err = p.Read(); err != nil {
				return err
			}
			for _, f := range st.Files {
				task.Log("Page file %s now: %s", f.Name, size(f.InitialSize, f.MaximumSize))
			}
		}
	}
	if w.drive == "" {
		return nil
	}
	var cur []pageFile
	for _, f := range st.Files {
		if len(f.Name) >= 2 && strings.EqualFold(f.Name[:2], w.drive) {
			cur = append(cur, f)
		}
	}
	if len(cur) > 1 {
		return fmt.Errorf("the drive %s has %d page file settings; this task manages one per drive. Remove the extra ones first", w.drive, len(cur))
	}
	if w.absent {
		if len(cur) == 0 {
			task.Log("Drive %s has no page file setting", w.drive)
			return nil
		}
		if len(st.Files) == 1 {
			task.Warning(fmt.Sprintf("%s is the only page file; after the restart Windows runs without one", cur[0].Name))
		}
		return ready.Change(r, "remove the page file setting "+cur[0].Name, p.Ready, func() error { return p.Remove(cur[0].Name) })
	}
	if len(cur) == 0 {
		name := w.drive + `\pagefile.sys`
		return ready.Change(r, fmt.Sprintf("create the page file %s with %s", name, size(w.initial, w.maximum)), p.Ready, func() error { return p.Create(name, w.initial, w.maximum) })
	}
	f := cur[0]
	if !w.sizes || f.InitialSize == w.initial && f.MaximumSize == w.maximum {
		return nil
	}
	return ready.Change(r, fmt.Sprintf("set the page file %s from %s to %s", f.Name, size(f.InitialSize, f.MaximumSize), size(w.initial, w.maximum)), p.Ready,
		func() error { return p.Update(f.Name, w.initial, w.maximum) })
}

// inputs reads and checks every input before anything is read from the machine.
func inputs() (want, error) {
	var w want
	var err error
	if w.automatic, w.automaticSet, err = task.Bool("automatic"); err != nil {
		return w, err
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return w, err
	}
	w.absent = state == "absent"
	if w.drive, err = drive(task.Input("drive")); err != nil {
		return w, err
	}
	in, max := task.Input("initialSize"), task.Input("maximumSize")
	if in != "" || max != "" {
		if in == "" || max == "" {
			return w, fmt.Errorf("give the inputs initialSize and maximumSize together, or neither")
		}
		if w.initial, err = sizeInput("initialSize", in); err != nil {
			return w, err
		}
		if w.maximum, err = sizeInput("maximumSize", max); err != nil {
			return w, err
		}
		if (w.initial == 0) != (w.maximum == 0) {
			return w, fmt.Errorf("the inputs initialSize and maximumSize are %d and %d; give both 0 for a size Windows picks, or both at least 16", w.initial, w.maximum)
		}
		if w.initial > w.maximum {
			return w, fmt.Errorf("the input initialSize, %d, is larger than the input maximumSize, %d", w.initial, w.maximum)
		}
		w.sizes = true
	}
	switch {
	case w.automatic && (w.drive != "" || w.sizes || w.absent):
		return w, fmt.Errorf("the input automatic is true, which manages the page file of every drive; leave drive, initialSize and maximumSize empty and state present")
	case !w.automatic && w.drive == "":
		return w, fmt.Errorf("the input drive is required unless automatic is true")
	case w.absent && w.sizes:
		return w, fmt.Errorf("the input state is absent; leave initialSize and maximumSize empty")
	}
	return w, nil
}

// drive accepts a drive letter such as C, c or C: and returns it as C:.
func drive(v string) (string, error) {
	if v == "" {
		return "", nil
	}
	d := strings.TrimSuffix(v, ":")
	if len(d) != 1 || !('A' <= d[0] && d[0] <= 'Z' || 'a' <= d[0] && d[0] <= 'z') {
		return "", fmt.Errorf("the input drive is %q; give a drive letter, such as C or C:", v)
	}
	return strings.ToUpper(d) + ":", nil
}

// sizeInput reads a size in MiB: 0, or from 16 to 16 TiB.
func sizeInput(name, v string) (int64, error) {
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n != 0 && (n < 16 || n > maxSize) {
		return 0, fmt.Errorf("the input %s is %q; give a whole number of MiB from 16 to %d, or 0", name, v, maxSize)
	}
	return n, nil
}

func size(initial, maximum int64) string {
	if initial == 0 && maximum == 0 {
		return "a size Windows picks"
	}
	return fmt.Sprintf("initial %d MiB, maximum %d MiB", initial, maximum)
}

func onOff(b bool) string { return map[bool]string{true: "on", false: "off"}[b] }
