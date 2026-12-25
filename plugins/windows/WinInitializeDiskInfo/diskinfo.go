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

// machine is the one read WinInitializeDiskInfo makes: every disk, each as the JSON object diskScript writes.
type machine interface {
	Disks() ([]json.RawMessage, error)
}

var inputNames = []string{"diskNumber", "uniqueid", "path"}

// selector holds the one input given; number is -1 when it is not set.
type selector struct {
	number         int
	uniqueID, path string
}

// key is the part of a disk the inputs select on, and whether it is initialized.
type key struct {
	Number      int    `json:"number"`
	UniqueID    string `json:"uniqueId"`
	Path        string `json:"path"`
	Initialized bool   `json:"initialized"`
}

func (s selector) matches(k key) bool {
	return (s.number < 0 || k.Number == s.number) && (s.uniqueID == "" || strings.EqualFold(k.UniqueID, s.uniqueID)) &&
		(s.path == "" || strings.EqualFold(k.Path, s.path))
}

// readInputs checks every input before anything is read.
func readInputs() (selector, error) {
	s := selector{number: -1, uniqueID: task.Input("uniqueid"), path: task.Input("path")}
	num := task.Input("diskNumber")
	given := 0
	for _, v := range []string{num, s.uniqueID, s.path} {
		if v != "" {
			given++
		}
	}
	if given > 1 {
		return s, errors.New("give only one of the inputs diskNumber, uniqueid and path")
	}
	if num != "" {
		n, err := strconv.ParseUint(num, 10, 16)
		if err != nil {
			return s, fmt.Errorf("the input diskNumber is %q; give a disk number, such as 1", num)
		}
		s.number = int(n)
	}
	// The unique id and path are only compared in Go; refusing these keeps a mistyped value from looking valid.
	const odd = "\"'`$;|<>"
	if v := s.uniqueID; v != "" {
		if err := check.Line("uniqueid", v); err != nil {
			return s, err
		}
		if strings.HasPrefix(v, "-") || len(v) > 256 || strings.ContainsAny(v, odd) {
			return s, fmt.Errorf("the input uniqueid is %q; give the UniqueId Get-Disk shows, at most 256 characters, not starting with -", v)
		}
	}
	if v := s.path; v != "" {
		if err := check.Line("path", v); err != nil {
			return s, err
		}
		if !strings.HasPrefix(v, `\\?\`) || len(v) < 5 || len(v) > 1024 || strings.ContainsAny(v, odd+" ") {
			return s, fmt.Errorf(`the input path is %q; give the Path Get-Disk shows, starting with \\?\`, v)
		}
	}
	return s, nil
}

func run(m machine) error {
	s, err := readInputs()
	if err != nil {
		return err
	}
	all, err := m.Disks()
	if err != nil {
		return fmt.Errorf("read the disks: %w", err)
	}
	found := []json.RawMessage{}
	raw := 0
	for _, d := range all {
		var k key
		if err := json.Unmarshal(d, &k); err != nil {
			return fmt.Errorf("read the disks: %w", err)
		}
		if s.matches(k) {
			found = append(found, d)
			if !k.Initialized {
				raw++
			}
		}
	}
	n := len(found)
	task.Log("%d of the %d disks match; %d of them are not initialized", n, len(all), raw)
	return infoout.Write("WinInitializeDiskInfo", map[string]any{"disks": found},
		map[string]string{"exists": strconv.FormatBool(n > 0), "count": strconv.Itoa(n), "uninitialized": strconv.Itoa(raw)})
}
