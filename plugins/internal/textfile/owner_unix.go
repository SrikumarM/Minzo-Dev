// SPDX-License-Identifier: Apache-2.0

//go:build unix

package textfile

import (
	"io/fs"
	"syscall"
)

// Owner is the user and group id of fi; ok is false where the OS has none.
func Owner(fi fs.FileInfo) (uid, gid int, ok bool) {
	if fi == nil {
		return 0, 0, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}
