// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"encoding/json"

	"minzo.dev/plugins/internal/winps"
)

type winMachine struct{}

func newMachine() machine { return winMachine{} }

// Volumes runs volumeScript; reading volumes needs no administrator rights, though some, such as the
// EFI system volume, are listed only to an administrator.
func (winMachine) Volumes() ([]json.RawMessage, error) {
	var res struct {
		Volumes []json.RawMessage `json:"volumes"`
	}
	err := winps.Run(winps.Script{Module: "Storage", Code: volumeScript}, nil, &res)
	return res.Volumes, err
}
