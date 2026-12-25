// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"minzo.dev/plugins/windows/internal/dism"
)

// winSystem is the real machine: dism.exe, and expand.exe for Expand.
type winSystem struct{ dism.Machine }

func open() (hotfixSystem, error) { return winSystem{}, nil }

func (winSystem) Expand(msu string) ([]string, func(), error) {
	dir, err := os.MkdirTemp("", "mz-hotfix-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	out, rc, err := dism.System32("expand.exe", "-F:*.cab", msu, dir)
	if err == nil && rc != 0 {
		err = fmt.Errorf("expand.exe exited with code %d: %s", rc, strings.Join(strings.Fields(out), " "))
	}
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	var cabs []string
	for _, e := range entries {
		// WSUSSCAN.cab holds the update's scan data for an update server, not a package.
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".cab") && !strings.EqualFold(e.Name(), "WSUSSCAN.cab") {
			cabs = append(cabs, filepath.Join(dir, e.Name()))
		}
	}
	return cabs, cleanup, nil
}
