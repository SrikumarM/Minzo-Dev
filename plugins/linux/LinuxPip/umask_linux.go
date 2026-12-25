// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import "syscall"

// setUmask sets the process umask, which pip and the virtualenv command inherit, and returns the old one.
func setUmask(mask int) int { return syscall.Umask(mask) }
