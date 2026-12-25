// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// machine is the one read WinFormatInfo makes: every volume, each as the JSON object volumeScript writes.
type machine interface {
	Volumes() ([]json.RawMessage, error)
}

var inputNames = []string{"driveLetter", "path", "label"}

// selector holds the one input given, or nothing to list every volume.
type selector struct{ letter, path, label string }

// key is the part of a volume the inputs select on.
type key struct {
	DriveLetter string `json:"driveLetter"`
	Path        string `json:"path"`
	Label       string `json:"fileSystemLabel"`
}

func (s selector) matches(k key) bool {
	return (s.letter == "" || strings.EqualFold(k.DriveLetter, s.letter)) && (s.path == "" || strings.EqualFold(k.Path, s.path)) &&
		(s.label == "" || strings.EqualFold(k.Label, s.label))
}

var volumePath = regexp.MustCompile(`(?i)^\\\\\?\\Volume\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\}\\?$`)

// readInputs checks every input before anything is read.
func readInputs() (selector, error) {
	s := selector{letter: task.Input("driveLetter"), path: task.Input("path"), label: task.Input("label")}
	given := 0
	for _, v := range []string{s.letter, s.path, s.label} {
		if v != "" {
			given++
		}
	}
	if given > 1 {
		return s, errors.New("give only one of the inputs driveLetter, path and label")
	}
	if l := s.letter; l != "" && (len(l) != 1 || !('a' <= l[0]|0x20 && l[0]|0x20 <= 'z')) {
		return s, fmt.Errorf("the input driveLetter is %q, not one letter such as E", l)
	}
	if s.path != "" {
		if !volumePath.MatchString(s.path) {
			return s, fmt.Errorf(`the input path is %q; give the volume path Get-Volume shows, such as \\?\Volume{3f0e6f2b-1c2d-4e5f-8a9b-0c1d2e3f4a5b}\`, s.path)
		}
		s.path = strings.TrimSuffix(s.path, `\`) + `\`
	}
	if s.label != "" {
		if err := check.Line("label", s.label); err != nil {
			return s, err
		}
		// The label is only compared in Go; these are the characters no label can hold (as WinFormat checks),
		// so a label such as Bob's $Data;1 that WinFormat gives can still be picked.
		if utf8.RuneCountInString(s.label) > 32 || strings.HasPrefix(s.label, "-") || strings.ContainsAny(s.label, `*?/\|:<>"`) {
			return s, fmt.Errorf(`the input label is %q; give a volume label of at most 32 characters, not starting with -, without * ? / \ | : < > or "`, s.label)
		}
	}
	return s, nil
}

func run(m machine) error {
	s, err := readInputs()
	if err != nil {
		return err
	}
	all, err := m.Volumes()
	if err != nil {
		return fmt.Errorf("read the volumes: %w", err)
	}
	found := []json.RawMessage{}
	for _, v := range all {
		var k key
		if err := json.Unmarshal(v, &k); err != nil {
			return fmt.Errorf("read the volumes: %w", err)
		}
		if s.matches(k) {
			found = append(found, v)
		}
	}
	task.Log("%d of the %d volumes match", len(found), len(all))
	n := len(found)
	return infoout.Write("WinFormatInfo", map[string]any{"volumes": found},
		map[string]string{"exists": strconv.FormatBool(n > 0), "count": strconv.Itoa(n)})
}
