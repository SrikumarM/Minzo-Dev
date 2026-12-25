// SPDX-License-Identifier: Apache-2.0

package main

import "golang.org/x/sys/unix"

func statfsOS(mount string) (*Size, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(mount, &st); err != nil {
		return nil, err
	}
	bs := uint64(st.Bsize)
	return &Size{
		SizeTotal: st.Blocks * bs, SizeAvailable: st.Bavail * bs, BlockSize: bs,
		BlockTotal: st.Blocks, BlockAvailable: st.Bavail, BlockUsed: st.Blocks - st.Bfree,
		InodeTotal: st.Files, InodeAvailable: st.Ffree, InodeUsed: st.Files - st.Ffree,
	}, nil
}
