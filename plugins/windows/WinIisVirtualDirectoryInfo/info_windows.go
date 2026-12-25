// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"minzo.dev/plugins/internal/winps"
	"minzo.dev/plugins/windows/internal/iis"
)

type winServer struct{}

func open() server { return winServer{} }

func (winServer) Role() error { return iis.Ready() }

func (winServer) List() ([]dir, error) {
	var r listResult
	err := winps.Run(iis.Script(listScript), nil, &r)
	return r.Items, err
}
