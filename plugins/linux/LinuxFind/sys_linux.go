// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io/fs"
	"syscall"
	"time"
)

// sys is what Linux keeps about a path beyond what fs.FileInfo gives.
type sys struct {
	ok              bool
	atime, ctime    time.Time
	ino, dev, nlink uint64
}

func sysOf(fi fs.FileInfo) sys {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return sys{}
	}
	return sys{
		ok:    true,
		atime: time.Unix(st.Atim.Sec, st.Atim.Nsec),
		ctime: time.Unix(st.Ctim.Sec, st.Ctim.Nsec),
		ino:   st.Ino,
		dev:   st.Dev,
		nlink: uint64(st.Nlink),
	}
}
