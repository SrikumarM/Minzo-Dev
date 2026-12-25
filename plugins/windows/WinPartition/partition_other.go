// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "errors"

// otherStorage exists so the package builds, vets and tests on every OS; the task ships for Windows only.
type otherStorage struct{}

var errWindowsOnly = errors.New("WinPartition runs on Windows agents only")

func open() storage                                                  { return otherStorage{} }
func (otherStorage) List() ([]disk, []partition, error)              { return nil, nil, errWindowsOnly }
func (otherStorage) SupportedSize(partition) (uint64, uint64, error) { return 0, 0, errWindowsOnly }
func (otherStorage) Protected() (map[string]string, error)           { return nil, errWindowsOnly }
func (otherStorage) Elevated() bool                                  { return false }
func (otherStorage) Create(newPartition) (partition, error)          { return partition{}, errWindowsOnly }
func (otherStorage) Change(disk, partition, string, any) error       { return errWindowsOnly }
