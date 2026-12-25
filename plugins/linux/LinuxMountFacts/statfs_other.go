// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

import "errors"

// The task runs on Linux agents only; this lets its tests build elsewhere.
func statfsOS(string) (*Size, error) { return nil, errors.New("not on Linux") }
