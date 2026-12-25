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
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// winSystem reads the real machine; it opens handles for reading attributes, the owner and data only.
type winSystem struct {
	owners map[string]string // account names by SID, so a big folder looks each owner up once
}

func newWinSystem() *winSystem { return &winSystem{owners: map[string]string{}} }

func toEntry(fi fs.FileInfo) (entry, error) {
	d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return entry{}, fmt.Errorf("no Windows attributes for %s", fi.Name())
	}
	return entry{Name: fi.Name(), Mode: fi.Mode(), Size: fi.Size(), Attrs: d.FileAttributes, Modified: fi.ModTime(),
		Created: time.Unix(0, d.CreationTime.Nanoseconds()), Accessed: time.Unix(0, d.LastAccessTime.Nanoseconds())}, nil
}

func (*winSystem) Lstat(path string) (entry, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return entry{}, err
	}
	return toEntry(fi)
}

// ReadDir takes the attributes and times from the folder listing itself, so an entry costs no extra open.
func (*winSystem) ReadDir(dir string) ([]entry, error) {
	des, err := os.ReadDir(dir)
	out := make([]entry, 0, len(des))
	for _, d := range des {
		fi, ierr := d.Info()
		if ierr != nil {
			continue // removed since the listing
		}
		if e, terr := toEntry(fi); terr == nil {
			out = append(out, e)
		}
	}
	return out, err
}

func (*winSystem) Readlink(path string) (string, error) { return os.Readlink(path) }

func (*winSystem) Real(path string) (string, error) { return filepath.EvalSymlinks(path) }

func (*winSystem) Open(path string) (io.ReadCloser, error) { return os.Open(path) }

// Owner reads the owner of the path itself, also of a link whose target is gone: the handle opens the
// reparse point, not its target, and asks only for READ_CONTROL.
func (s *winSystem) Owner(path string) (string, error) {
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
	key := sid.String()
	if name, ok := s.owners[key]; ok {
		return name, nil
	}
	name, domain, _, err := sid.LookupAccount("")
	switch {
	case err != nil:
		name = key // an account that no longer exists, or a domain that cannot be reached
	case domain != "":
		name = domain + `\` + name
	}
	s.owners[key] = name
	return name, nil
}
