// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import (
	"errors"
	"time"
)

// winHost exists so the task builds on any OS for its tests; every read fails.
type winHost struct{}

var errNotWindows = errors.New("WinFacts runs only on a Windows agent")

func (winHost) Names() (names, error)             { return names{}, errNotWindows }
func (winHost) Version() osVersion                { return osVersion{} }
func (winHost) Reg(string, string) (string, bool) { return "", false }
func (winHost) Memory() (memory, error)           { return memory{}, errNotWindows }
func (winHost) CPUs() ([]byte, error)             { return nil, errNotWindows }
func (winHost) Firmware() ([]byte, error)         { return nil, errNotWindows }
func (winHost) Adapters() ([]adapter, error)      { return nil, errNotWindows }
func (winHost) Uptime() time.Duration             { return 0 }
func (winHost) Now() time.Time                    { return time.Now() }
func (winHost) Environ() []string                 { return nil }
func (winHost) User() (userInfo, error)           { return userInfo{}, errNotWindows }
func (winHost) Join() (joinInfo, error)           { return joinInfo{}, errNotWindows }
