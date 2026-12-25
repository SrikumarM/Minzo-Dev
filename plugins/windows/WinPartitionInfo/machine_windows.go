// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"encoding/json"

	"minzo.dev/plugins/internal/winps"
)

type winMachine struct{}

func newMachine() machine { return winMachine{} }

// Partitions runs partitionScript; reading partitions needs no administrator rights.
func (winMachine) Partitions() ([]json.RawMessage, error) {
	var res struct {
		Partitions []json.RawMessage `json:"partitions"`
	}
	err := winps.Run(winps.Script{Module: "Storage", Code: partitionScript}, nil, &res)
	return res.Partitions, err
}
