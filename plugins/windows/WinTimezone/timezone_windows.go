// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const zonesKey = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Time Zones`

type winClock struct{ tzutil string }

// open finds tzutil.exe in the system folder, not on PATH, so another tzutil.exe cannot stand in for it.
func open() (clock, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, fmt.Errorf("find the system folder: %w", err)
	}
	p := filepath.Join(dir, "tzutil.exe")
	if _, err := os.Stat(p); err != nil {
		return nil, fmt.Errorf("tzutil.exe was not found in %s; this task needs it to read and set the time zone", dir)
	}
	return winClock{tzutil: p}, nil
}

// Zones lists the subkeys of the Time Zones key. The TZI value holds the zone's rule; a StandardDate
// month of 0 means the zone has no daylight saving time. A zone without a readable TZI counts as having it.
func (w winClock) Zones() ([]zone, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, zonesKey, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE)
	if err != nil {
		return nil, fmt.Errorf(`read HKLM\%s: %w`, zonesKey, err)
	}
	defer k.Close()
	names, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return nil, fmt.Errorf(`read HKLM\%s: %w`, zonesKey, err)
	}
	zones := make([]zone, 0, len(names))
	for _, n := range names {
		z := zone{ID: n, DST: true}
		if s, err := registry.OpenKey(k, n, registry.QUERY_VALUE); err == nil {
			if tzi, _, err := s.GetBinaryValue("TZI"); err == nil && len(tzi) >= 44 {
				z.DST = binary.LittleEndian.Uint16(tzi[14:]) != 0
			}
			s.Close()
		}
		zones = append(zones, z)
	}
	return zones, nil
}

func (w winClock) Current() (string, error) {
	out, err := exec.Command(w.tzutil, "/g").CombinedOutput()
	cur := strings.TrimSpace(string(out))
	if err != nil {
		return "", fmt.Errorf("tzutil /g: %w: %s", err, cur)
	}
	if cur == "" {
		return "", fmt.Errorf("tzutil /g printed nothing")
	}
	return cur, nil
}

// Set passes id as one argument, with no shell; the id was checked against the registry list first.
func (w winClock) Set(id string) error {
	out, err := exec.Command(w.tzutil, "/s", id).CombinedOutput()
	if err == nil {
		return nil
	}
	msg := fmt.Sprintf("tzutil /s: %v: %s", err, strings.TrimSpace(string(out)))
	if !windows.GetCurrentProcessToken().IsElevated() {
		msg += " (changing the time zone needs an agent running as administrator)"
	}
	return fmt.Errorf("%s", msg)
}
