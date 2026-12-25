// SPDX-License-Identifier: Apache-2.0

//go:build unix

package main

import "syscall"

// setUmask sets the umask git and the files it writes get.
func setUmask(m int) { syscall.Umask(m) }
