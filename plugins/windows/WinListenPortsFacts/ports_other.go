// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

type winSystem struct{}

func newWinSystem() *winSystem { return &winSystem{} }

func (*winSystem) Conns() ([]conn, error) {
	return nil, errors.New("WinListenPortsFacts runs only on a Windows agent")
}
func (*winSystem) Process(uint32) proc { return proc{} }
func (*winSystem) Elevated() bool      { return false }
