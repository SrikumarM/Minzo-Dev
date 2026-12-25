// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

// umask is the usual Linux default; the task runs on Linux only, this lets its tests build elsewhere.
func umask() uint32 { return 0o022 }
