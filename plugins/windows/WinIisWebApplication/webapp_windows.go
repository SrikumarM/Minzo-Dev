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

func (winServer) Read(q query) (current, error) {
	var c current
	err := winps.Run(iis.Script(readScript), q, &c)
	return c, err
}

func (winServer) Apply(c change) error { return winps.Run(iis.Script(applyScript), c, nil) }
