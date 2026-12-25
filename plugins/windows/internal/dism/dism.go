// SPDX-License-Identifier: Apache-2.0

// Package dism runs dism.exe against the running Windows and reads its listings, for WinOptionalFeature,
// WinCapability and WinHotfix.
package dism

import (
	"errors"
	"fmt"
	"strings"
)

// System is the machine as the task sees it. The Windows build runs dism.exe from the system folder;
// tests fake it.
type System interface {
	Elevated() bool
	// Dism runs dism.exe with args and returns its output and exit code; err only when it could not start.
	Dism(args ...string) (out string, rc int, err error)
}

// ErrNotElevated: dism.exe refuses every /Online command, reads too, without administrator rights.
var ErrNotElevated = errors.New("DISM needs an agent running as administrator, also to read the state for checkOnly")

// Run runs dism.exe against the running Windows, with English output so the listings parse the same
// on every display language. Exit code 3010 (and 1641) is success that needs a restart.
func Run(s System, args ...string) (out string, reboot bool, err error) {
	out, rc, err := s.Dism(append([]string{"/Online", "/English"}, args...)...)
	switch {
	case err != nil:
		return "", false, fmt.Errorf("run dism.exe: %w", err)
	case rc == 0:
		return out, false, nil
	case rc == 3010 || rc == 1641:
		return out, true, nil
	case rc > 0xffff || rc < 0:
		return out, false, fmt.Errorf("dism.exe failed with error %#x: %s", uint32(rc), dismError(out))
	}
	return out, false, fmt.Errorf("dism.exe failed with error %d: %s", rc, dismError(out))
}

// dismError is the message of a failed run: the text after its "Error:" line, without the log file line.
func dismError(out string) string {
	var msg []string
	after := false
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(l, "Error:"):
			after = true
		case after && l != "" && !strings.HasPrefix(l, "The DISM log file"):
			msg = append(msg, l)
		}
	}
	if len(msg) == 0 {
		return "no message; see the DISM log in C:\\Windows\\Logs\\DISM\\dism.log"
	}
	return strings.Join(msg, " ")
}

// Table reads the rows of a /Format:Table listing: the cells of every line holding " | " below the header.
func Table(out string) [][]string {
	var rows [][]string
	header := false
	for _, l := range strings.Split(out, "\n") {
		if !strings.Contains(l, " | ") {
			continue
		}
		cells := strings.Split(l, "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if strings.Trim(cells[0], "-") == "" {
			continue // a ---- | ---- line
		}
		if !header {
			header = true
			continue
		}
		rows = append(rows, cells)
	}
	return rows
}

// Fields reads the "Name : value" lines of an info listing, keyed by the lower-case name.
func Fields(out string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(l, " : "); ok {
			m[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	return m
}
