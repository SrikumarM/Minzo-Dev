// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

import "errors"

// The task runs only on Linux; these let the package build elsewhere for vet and tests.
func uname() (uts, error) { return uts{}, errors.New("uname needs Linux") }

func statfs(string) (fsStat, error) { return fsStat{}, errors.New("statfs needs Linux") }
