// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherDNS exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherDNS struct{}

var errWindowsOnly = errors.New("WinDnsClient runs on Windows agents only")

func open() dnsClient                                { return otherDNS{} }
func (otherDNS) Adapters() ([]adapter, error)        { return nil, errWindowsOnly }
func (otherDNS) Set(adapter, family, []string) error { return errWindowsOnly }
func (otherDNS) Ready() error                        { return errWindowsOnly }
