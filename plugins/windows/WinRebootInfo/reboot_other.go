// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

type winReader struct{}

var errNotWindows = errors.New("WinRebootInfo runs only on a Windows agent")

func (winReader) KeyExists(string) (bool, error)            { return false, errNotWindows }
func (winReader) Value(string, string) (value, bool, error) { return value{}, false, errNotWindows }
