// SPDX-License-Identifier: Apache-2.0

//go:build linux

package textfile

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// content are the attributes that describe the old bytes, not who may use the file: the kernel drops file
// capabilities on a write, and IMA/EVM values are a hash of the content.
var content = []string{"security.capability", "security.ima", "security.evm"}

// keepSecurity gives path the extended attributes of from: its POSIX ACL, SELinux label and user.* values.
// Ones the temporary file got from its folder (such as a default ACL) and from lacks are removed.
func keepSecurity(path, from string) (warning string, err error) {
	return "", copyXattrs(path, from)
}

func copyXattrs(path, from string) error {
	want, err := xattrNames(from)
	if errors.Is(err, unix.ENOTSUP) {
		return nil
	}
	if err != nil {
		return err
	}
	have, err := xattrNames(path)
	if err != nil {
		return err
	}
	for _, n := range have {
		if !slices.Contains(want, n) && !slices.Contains(content, n) {
			if err := unix.Removexattr(path, n); err != nil {
				return fmt.Errorf("remove %s: %w", n, err)
			}
		}
	}
	for _, n := range want {
		if slices.Contains(content, n) {
			continue
		}
		v, err := xattr(from, n)
		if err != nil {
			return fmt.Errorf("read %s: %w", n, err)
		}
		if cur, err := xattr(path, n); err == nil && bytes.Equal(cur, v) {
			continue // the same already, as the SELinux label often is: setting it may need rights we lack
		}
		if err := unix.Setxattr(path, n, v, 0); err != nil {
			return fmt.Errorf("set %s: %w", n, err)
		}
	}
	return nil
}

func xattrNames(path string) ([]string, error) {
	n, err := unix.Listxattr(path, nil)
	if err != nil || n == 0 {
		return nil, err
	}
	b := make([]byte, n)
	if n, err = unix.Listxattr(path, b); err != nil {
		return nil, err
	}
	return strings.FieldsFunc(string(b[:n]), func(r rune) bool { return r == 0 }), nil
}

func xattr(path, name string) ([]byte, error) {
	n, err := unix.Getxattr(path, name, nil)
	if err != nil || n == 0 {
		return nil, err
	}
	b := make([]byte, n)
	n, err = unix.Getxattr(path, name, b)
	return b[:n], err
}

// releaseSecurity does nothing on Linux: deleting a file depends on its folder, not on its attributes.
func releaseSecurity(string) {}
