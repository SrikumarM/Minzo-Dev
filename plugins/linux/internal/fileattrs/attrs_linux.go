// SPDX-License-Identifier: Apache-2.0

//go:build linux

package fileattrs

import (
	"errors"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// GetFlags reads the chattr flags of path, as lsattr does.
func GetFlags(path string) (uint32, error) {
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

// SetFlags sets the chattr flags of path, as chattr does.
func SetFlags(path string, flags uint32) error {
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

// getLabel reads the SELinux context of path; errUnsupported when SELinux is not enabled.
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
