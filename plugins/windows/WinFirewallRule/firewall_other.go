// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherFirewall exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherFirewall struct{}

var errWindowsOnly = errors.New("WinFirewallRule runs on Windows agents only")

func open() firewall                                      { return otherFirewall{} }
func (otherFirewall) Find(string) ([]rule, error)         { return nil, errWindowsOnly }
func (otherFirewall) Create(map[string]any) error         { return errWindowsOnly }
func (otherFirewall) Update(string, map[string]any) error { return errWindowsOnly }
func (otherFirewall) Remove(string) error                 { return errWindowsOnly }
func (otherFirewall) Ready() error                        { return errWindowsOnly }
