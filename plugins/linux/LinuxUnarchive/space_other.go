// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

import "math"

// statFree has no limit off Linux; the task runs on Linux only, this lets its tests build elsewhere.
func statFree(string) (free, total uint64, err error) { return math.MaxUint64, math.MaxUint64, nil }
