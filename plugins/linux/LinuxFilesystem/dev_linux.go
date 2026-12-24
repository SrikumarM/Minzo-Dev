// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// statDevice resolves links and reads what p is: a block device (with its numbers) or a regular file.
func statDevice(p string) (devInfo, error) {
	real, err := filepath.EvalSymlinks(p)
	if errors.Is(err, fs.ErrNotExist) {
		return devInfo{}, fmt.Errorf("the device %s does not exist", p)
	}
	if err != nil {
		return devInfo{}, fmt.Errorf("the device %s: %w", p, err)
	}
	var st unix.Stat_t
	if err := unix.Stat(real, &st); err != nil {
		return devInfo{}, fmt.Errorf("the device %s: %w", p, err)
	}
	d := devInfo{path: real}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFBLK:
		d.block, d.major, d.minor = true, unix.Major(st.Rdev), unix.Minor(st.Rdev)
	case unix.S_IFREG:
		d.size = st.Size
	default:
		return devInfo{}, fmt.Errorf("the device %s is not a block device or a regular file", p)
	}
	return d, nil
}
