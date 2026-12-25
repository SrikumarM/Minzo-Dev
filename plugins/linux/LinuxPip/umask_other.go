// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

// setUmask does nothing where there is no umask; the task runs on Linux only.
func setUmask(mask int) int { return mask }
