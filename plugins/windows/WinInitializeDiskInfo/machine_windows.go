// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"encoding/json"

	"minzo.dev/plugins/internal/winps"
)

type winMachine struct{}

func newMachine() machine { return winMachine{} }

// Disks runs diskScript; reading disks needs no administrator rights.
func (winMachine) Disks() ([]json.RawMessage, error) {
	var res struct {
		Disks []json.RawMessage `json:"disks"`
	}
	err := winps.Run(winps.Script{Module: "Storage", Code: diskScript}, nil, &res)
	return res.Disks, err
}
