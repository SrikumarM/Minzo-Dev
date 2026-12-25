// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// details says what diskScript adds to each disk; it is the script's only parameter.
type details struct {
	Partitions     bool `json:"partitions"`
	Volumes        bool `json:"volumes"`
	PhysicalDisk   bool `json:"physicalDisk"`
	VirtualDisk    bool `json:"virtualDisk"`
	Win32DiskDrive bool `json:"win32DiskDrive"`
}

// machine is the one read WinDiskInfo makes: every disk with the details asked, each as the JSON object
// diskScript writes.
type machine interface {
	Disks(d details) ([]json.RawMessage, error)
}

var inputNames = []string{"diskNumber", "uniqueId", "path", "filter"}

// selector holds the one disk input given; number is -1 when it is not set.
type selector struct {
	number         int
	uniqueID, path string
}

// key is the part of a disk the inputs select on.
type key struct {
	Number   int    `json:"number"`
	UniqueID string `json:"uniqueId"`
	Path     string `json:"path"`
}

func (s selector) matches(k key) bool {
	return (s.number < 0 || k.Number == s.number) && (s.uniqueID == "" || strings.EqualFold(k.UniqueID, s.uniqueID)) &&
		(s.path == "" || strings.EqualFold(k.Path, s.path))
}

// readInputs checks every input before anything is read.
func readInputs() (selector, details, error) {
	s := selector{number: -1, uniqueID: task.Input("uniqueId"), path: task.Input("path")}
	num := task.Input("diskNumber")
	given := 0
	for _, v := range []string{num, s.uniqueID, s.path} {
		if v != "" {
			given++
		}
	}
	if given > 1 {
		return s, details{}, errors.New("give only one of the inputs diskNumber, uniqueId and path")
	}
	if num != "" {
		n, err := strconv.ParseUint(num, 10, 16)
		if err != nil {
			return s, details{}, fmt.Errorf("the input diskNumber is %q; give a disk number, such as 1", num)
		}
		s.number = int(n)
	}
	// The unique id and path are only compared in Go; refusing these keeps a mistyped value from looking valid.
	const odd = "\"'`$;|<>"
	if v := s.uniqueID; v != "" {
		if err := check.Line("uniqueId", v); err != nil {
			return s, details{}, err
		}
		if strings.HasPrefix(v, "-") || len(v) > 256 || strings.ContainsAny(v, odd) {
			return s, details{}, fmt.Errorf("the input uniqueId is %q; give the UniqueId Get-Disk shows, at most 256 characters, not starting with -", v)
		}
	}
	if v := s.path; v != "" {
		if err := check.Line("path", v); err != nil {
			return s, details{}, err
		}
		if !strings.HasPrefix(v, `\\?\`) || len(v) < 5 || len(v) > 1024 || strings.ContainsAny(v, odd+" ") {
			return s, details{}, fmt.Errorf(`the input path is %q; give the Path Get-Disk shows, starting with \\?\`, v)
		}
	}
	d, err := readFilter()
	return s, d, err
}

// readFilter reads filter: empty asks for every detail, none for no detail.
func readFilter() (details, error) {
	items := task.List("filter")
	if len(items) == 0 {
		return details{true, true, true, true, true}, nil
	}
	var d details
	for _, it := range items {
		switch strings.ToLower(it) {
		case "none":
			if len(items) > 1 {
				return d, errors.New("the input filter holds none and other values; give none alone")
			}
		case "partitions":
			d.Partitions = true
		case "volumes":
			d.Volumes, d.Partitions = true, true
		case "physicaldisk":
			d.PhysicalDisk = true
		case "virtualdisk":
			d.VirtualDisk = true
		case "win32diskdrive":
			d.Win32DiskDrive = true
		default:
			return d, fmt.Errorf("the input filter holds %q, not one of partitions, volumes, physicalDisk, virtualDisk, win32DiskDrive and none", it)
		}
	}
	return d, nil
}

func run(m machine) error {
	s, d, err := readInputs()
	if err != nil {
		return err
	}
	all, err := m.Disks(d)
	if err != nil {
		return fmt.Errorf("read the disks: %w", err)
	}
	found := []json.RawMessage{}
	for _, raw := range all {
		var k key
		if err := json.Unmarshal(raw, &k); err != nil {
			return fmt.Errorf("read the disks: %w", err)
		}
		if s.matches(k) {
			found = append(found, raw)
		}
	}
	n := len(found)
	task.Log("%d of the %d disks match", n, len(all))
	return infoout.Write("WinDiskInfo", map[string]any{"disks": found},
		map[string]string{"exists": strconv.FormatBool(n > 0), "count": strconv.Itoa(n)})
}
