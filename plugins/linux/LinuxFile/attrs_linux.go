// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// getFlags reads the chattr flags of path, as lsattr does.
func getFlags(path string) (uint32, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	v, err := unix.IoctlGetUint32(int(f.Fd()), unix.FS_IOC_GETFLAGS)
	if unsupported(err) {
		return 0, errUnsupported
	}
	return v, err
}

// setFlags sets the chattr flags of path, as chattr does.
func setFlags(path string, flags uint32) error {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return unix.IoctlSetPointerInt(int(f.Fd()), unix.FS_IOC_SETFLAGS, int(flags))
}

func unsupported(err error) bool {
	return errors.Is(err, unix.ENOTTY) || errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EINVAL)
}

// getLabel reads the SELinux context of path (a link itself); errUnsupported when SELinux is not enabled.
func getLabel(path string) (string, error) {
	if _, err := os.Stat("/sys/fs/selinux/enforce"); err != nil {
		return "", errUnsupported
	}
	b := make([]byte, 1024)
	n, err := unix.Lgetxattr(path, "security.selinux", b)
	if unsupported(err) || errors.Is(err, unix.ENODATA) {
		return "", errUnsupported
	}
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(b[:n]), "\x00"), nil
}

// setLabel sets the SELinux context of path, ended with a NUL as the SELinux library writes it.
func setLabel(path, label string) error {
	return unix.Lsetxattr(path, "security.selinux", append([]byte(label), 0), 0)
}

// fileTimes is the access and modification time of fi.
func fileTimes(fi fs.FileInfo) (atime, mtime time.Time) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return time.Unix(st.Atim.Unix()), fi.ModTime()
	}
	return fi.ModTime(), fi.ModTime()
}

// setTimes sets the access and modification time of path, a link itself; a zero time is left as it is.
func setTimes(path string, atime, mtime time.Time) error {
	ts := make([]unix.Timespec, 2)
	for i, t := range []time.Time{atime, mtime} {
		if t.IsZero() {
			ts[i] = unix.Timespec{Nsec: unix.UTIME_OMIT}
		} else {
			ts[i] = unix.NsecToTimespec(t.UnixNano())
		}
	}
	return unix.UtimesNanoAt(unix.AT_FDCWD, path, ts, unix.AT_SYMLINK_NOFOLLOW)
}
