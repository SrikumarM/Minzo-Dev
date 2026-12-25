// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

type winSystem struct{}

var errNotWindows = errors.New("WinProductFacts runs only on a Windows agent")

func (winSystem) String(string, string) (string, bool, error) { return "", false, errNotWindows }
func (winSystem) Firmware(string, string) ([]byte, error)     { return nil, errNotWindows }
func (winSystem) Licenses() ([]license, error)                { return nil, errNotWindows }
