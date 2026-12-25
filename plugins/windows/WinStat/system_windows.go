// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// winSystem reads the real machine; it opens handles for reading attributes, the owner and data only.
type winSystem struct{}

func toEntry(fi fs.FileInfo) (entry, error) {
	d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return entry{}, fmt.Errorf("no Windows attributes for %s", fi.Name())
	}
	return entry{Mode: fi.Mode(), Size: fi.Size(), ModTime: fi.ModTime(), Attrs: d.FileAttributes,
		Created: time.Unix(0, d.CreationTime.Nanoseconds())}, nil
}

func (winSystem) Lstat(path string) (entry, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return entry{}, err
	}
	return toEntry(fi)
}

func (winSystem) Stat(path string) (entry, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return entry{}, err
	}
	return toEntry(fi)
}

func (winSystem) Readlink(path string) (string, error) { return os.Readlink(path) }

func (winSystem) Open(path string) (io.ReadCloser, error) { return os.Open(path) }

// Owner reads the owner of the path itself, also of a link whose target is gone: the handle opens the
// reparse point, not its target, and asks only for READ_CONTROL.
func (winSystem) Owner(path string) (string, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(p, windows.READ_CONTROL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return "", err
	}
	sid, _, err := sd.Owner()
	if err != nil {
		return "", err
	}
	if sid == nil {
		return "", errors.New("the security descriptor has no owner")
	}
	name, domain, _, err := sid.LookupAccount("")
	if err != nil {
		return sid.String(), nil // an account that no longer exists, or a domain that cannot be reached
	}
	if domain == "" {
		return name, nil
	}
	return domain + `\` + name, nil
}

// Version reads the fixed file and product versions of the version resource, as a.b.c.d.
func (winSystem) Version(path string) (string, string, error) {
	var zero windows.Handle
	n, err := windows.GetFileVersionInfoSize(path, &zero)
	if n == 0 {
		if noVersion(err) {
			return "", "", nil
		}
		return "", "", err
	}
	buf := make([]byte, n)
	if err := windows.GetFileVersionInfo(path, 0, n, unsafe.Pointer(&buf[0])); err != nil {
		return "", "", err
	}
	var fixed *windows.VS_FIXEDFILEINFO
	var l uint32
	if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\`, unsafe.Pointer(&fixed), &l); err != nil || fixed == nil ||
		uintptr(l) < unsafe.Sizeof(*fixed) || fixed.Signature != 0xFEEF04BD {
		return "", "", nil
	}
	v := func(ms, ls uint32) string { return fmt.Sprintf("%d.%d.%d.%d", ms>>16, ms&0xffff, ls>>16, ls&0xffff) }
	file, product := v(fixed.FileVersionMS, fixed.FileVersionLS), v(fixed.ProductVersionMS, fixed.ProductVersionLS)
	runtime.KeepAlive(buf)
	return file, product, nil
}

// noVersion reports the errors of a file without a version resource, or not an executable image at all.
func noVersion(err error) bool {
	for _, e := range []windows.Errno{windows.ERROR_RESOURCE_DATA_NOT_FOUND, windows.ERROR_RESOURCE_TYPE_NOT_FOUND,
		windows.ERROR_RESOURCE_NAME_NOT_FOUND, windows.ERROR_BAD_EXE_FORMAT, 1814 /* ERROR_RESOURCE_LANG_NOT_FOUND */} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

func (winSystem) Resolve(path string) (string, error) { return filepath.EvalSymlinks(path) }

func (winSystem) DirSize(path string) (int64, error) { return dirSize(path) }
