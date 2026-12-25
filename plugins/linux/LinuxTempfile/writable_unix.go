// SPDX-License-Identifier: Apache-2.0

//go:build unix

package main

import (
	"errors"
	"os"
	"syscall"
)

// On Linux the agent's user may create entries in dir when it is root or has write and search rights there.
// Only a refusal for rights counts: another error, such as a read-only file system, is left to the create.
func init() {
	writable = func(dir string) bool {
		if os.Geteuid() == 0 {
			return true
		}
		err := syscall.Access(dir, 0x2|0x1) // W_OK|X_OK
		return !errors.Is(err, syscall.EACCES) && !errors.Is(err, syscall.EPERM)
	}
}
