// SPDX-License-Identifier: Apache-2.0

package main

import "golang.org/x/sys/unix"

func uname() (uts, error) {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return uts{}, err
	}
	return uts{unix.ByteSliceToString(u.Sysname[:]), unix.ByteSliceToString(u.Nodename[:]),
		unix.ByteSliceToString(u.Release[:]), unix.ByteSliceToString(u.Version[:]), unix.ByteSliceToString(u.Machine[:])}, nil
}

func statfs(path string) (fsStat, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil {
		return fsStat{}, err
	}
	return fsStat{uint64(s.Bsize), s.Blocks, s.Bfree, s.Bavail, s.Files, s.Ffree}, nil
}
