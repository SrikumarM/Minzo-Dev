// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

import (
	"io/fs"
	"time"
)

// sys is empty off Linux: the task runs on Linux, this only lets the tests build elsewhere.
type sys struct {
	ok              bool
	atime, ctime    time.Time
	ino, dev, nlink uint64
}

func sysOf(fs.FileInfo) sys { return sys{} }
