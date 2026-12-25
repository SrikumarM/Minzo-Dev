// SPDX-License-Identifier: Apache-2.0

package main

import "syscall"

// statFree is the bytes an unprivileged user may still write on the file system holding dir, and its size.
func statFree(dir string) (free, total uint64, err error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(dir, &s); err != nil {
		return 0, 0, err
	}
	bs := uint64(s.Frsize) // the unit of the block counts, as statvfs and df use it
	if bs == 0 {
		bs = uint64(s.Bsize)
	}
	return s.Bavail * bs, s.Blocks * bs, nil
}
