// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"encoding/json"

	"minzo.dev/plugins/internal/winps"
)

type winMachine struct{}

func newMachine() machine { return winMachine{} }

// Disks runs diskScript; reading disks needs no administrator rights, though some volumes, such as the
// EFI system volume, are listed only to an administrator.
func (winMachine) Disks(d details) ([]json.RawMessage, error) {
	var res struct {
		Disks []json.RawMessage `json:"disks"`
	}
	err := winps.Run(winps.Script{Module: "Storage", Code: diskScript}, d, &res)
	return res.Disks, err
}
