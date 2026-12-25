// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"strconv"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/iis"
)

// server is IIS on this machine. Pools returns each pool as the script wrote it, one JSON object per pool,
// sorted by name; name "" means every pool.
type server interface {
	Role() error
	Pools(name string) ([]json.RawMessage, error)
}

func run(s server) error {
	name := task.Input("name")
	if name != "" {
		if err := iis.CheckName("name", name); err != nil {
			return err
		}
	}
	if err := s.Role(); err != nil {
		return err
	}
	pools, err := s.Pools(name)
	if err != nil {
		return err
	}
	if pools == nil {
		pools = []json.RawMessage{}
	}
	task.Log("Found %d app pools", len(pools))
	return infoout.Write("WinIisWebAppPoolInfo", map[string]any{"exists": len(pools) > 0, "appPools": pools},
		map[string]string{"exists": strconv.FormatBool(len(pools) > 0), "count": strconv.Itoa(len(pools))})
}
