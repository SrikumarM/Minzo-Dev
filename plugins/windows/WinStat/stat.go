// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// entry is what a stat of one path gives.
type entry struct {
	Mode    fs.FileMode
	Size    int64
	ModTime time.Time
	Created time.Time
	Attrs   uint32 // the Win32 FILE_ATTRIBUTE_* bits
}

// system is every read WinStat makes; nothing in it changes anything.
type system interface {
	Lstat(path string) (entry, error) // the path itself; an error matching fs.ErrNotExist when missing
	Stat(path string) (entry, error)  // through a link to what it points to
	Readlink(path string) (string, error)
	Open(path string) (io.ReadCloser, error)
	Owner(path string) (string, error)                     // DOMAIN\name of the path itself
	Version(path string) (file, product string, err error) // empty when the file has no version resource
}

const (
	attrDirectory = 0x10
	attrReparse   = 0x400
	attrRemote    = 0x1000 | 0x40000 | 0x400000 // Offline, RecallOnOpen, RecallOnDataAccess
	defaultMax    = 1 << 30
)

// attrNames are the Win32 attribute bits by the names .NET and PowerShell give them, in bit order.
var attrNames = []struct {
	bit  uint32
	name string
}{
	{0x1, "ReadOnly"}, {0x2, "Hidden"}, {0x4, "System"}, {0x10, "Directory"}, {0x20, "Archive"}, {0x40, "Device"},
	{0x80, "Normal"}, {0x100, "Temporary"}, {0x200, "SparseFile"}, {0x400, "ReparsePoint"}, {0x800, "Compressed"},
	{0x1000, "Offline"}, {0x2000, "NotContentIndexed"}, {0x4000, "Encrypted"}, {0x8000, "IntegrityStream"},
	{0x10000, "Virtual"}, {0x20000, "NoScrubData"}, {0x40000, "RecallOnOpen"}, {0x80000, "Pinned"},
	{0x100000, "Unpinned"}, {0x400000, "RecallOnDataAccess"},
}

// attributes names the bits of a, in bit order, with any unknown bits as one hex number at the end.
func attributes(a uint32) string {
	var names []string
	for _, n := range attrNames {
		if a&n.bit != 0 {
			names = append(names, n.name)
			a &^= n.bit
		}
	}
	if a != 0 {
		names = append(names, fmt.Sprintf("0x%X", a))
	}
	return strings.Join(names, ",")
}

type inputs struct {
	path, checksum string
	maxSize        int
	failIfMissing  bool
}

// readInputs checks every input before anything is read.
func readInputs() (inputs, error) {
	var in inputs
	var err error
	if in.path, err = task.Required("path"); err != nil {
		return in, err
	}
	if err := check.Path("path", in.path); err != nil {
		return in, err
	}
	if in.checksum, err = task.Choice("checksum", "none", "sha256", "sha1", "md5"); err != nil {
		return in, err
	}
	if in.checksum == "" {
		in.checksum = "none"
	}
	if in.maxSize, err = task.Int("maxSize", defaultMax); err != nil {
		return in, err
	}
	if in.maxSize < 1 {
		return in, fmt.Errorf("the input maxSize is %d; give a size in bytes of at least 1", in.maxSize)
	}
	if in.failIfMissing, _, err = task.Bool("failIfMissing"); err != nil {
		return in, err
	}
	return in, nil
}

// facts are the outputs, each empty when it does not apply.
type facts struct {
	exists, typ, size, lastWriteTime, creationTime, attributes, owner, linkTarget, fileVersion, productVersion, checksum string
}

func (f facts) outputs() [][2]string {
	return [][2]string{{"exists", f.exists}, {"type", f.typ}, {"size", f.size}, {"lastWriteTime", f.lastWriteTime},
		{"creationTime", f.creationTime}, {"attributes", f.attributes}, {"owner", f.owner}, {"linkTarget", f.linkTarget},
		{"fileVersion", f.fileVersion}, {"productVersion", f.productVersion}, {"checksum", f.checksum}}
}

func run(_ *task.Run, sys system) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	f, err := stat(sys, in)
	if err != nil {
		return err
	}
	for _, o := range f.outputs() {
		task.SetOutput(o[0], o[1])
		if o[1] != "" {
			task.Log("%s: %s", o[0], o[1])
		}
	}
	return nil
}

func stat(sys system, in inputs) (facts, error) {
	e, err := sys.Lstat(in.path)
	if errors.Is(err, fs.ErrNotExist) {
		if in.failIfMissing {
			return facts{}, fmt.Errorf("the path %s does not exist, and the input failIfMissing is true", in.path)
		}
		task.Log("%s does not exist", in.path)
		return facts{exists: "false"}, nil
	}
	if err != nil {
		return facts{}, fmt.Errorf("read %s: %w", in.path, err)
	}
	f := facts{exists: "true", lastWriteTime: rfc3339(e.ModTime), creationTime: rfc3339(e.Created), attributes: attributes(e.Attrs)}

	// A junction is not ModeSymlink but ModeIrregular with the reparse point bit; Readlink reads both.
	// Other reparse points, such as cloud files, are described as the file or folder they stand for.
	if e.Mode&fs.ModeSymlink != 0 || e.Mode&fs.ModeIrregular != 0 && e.Attrs&attrReparse != 0 {
		if t, err := sys.Readlink(in.path); err == nil {
			f.typ, f.linkTarget = "link", t
		} else if e.Mode&fs.ModeSymlink != 0 {
			f.typ = "link"
			task.Warning(fmt.Sprintf("read the target of the link %s: %v", in.path, err))
		}
	}
	if f.typ == "" {
		f.typ = "file"
		if isDir(e) {
			f.typ = "directory"
		}
	}
	if f.typ == "file" {
		f.size = strconv.FormatInt(e.Size, 10)
	}
	if f.owner, err = sys.Owner(in.path); err != nil {
		f.owner = ""
		task.Warning(fmt.Sprintf("read the owner of %s: %v", in.path, err))
	}

	// Content is read through a link: content, when ok, is what the path's data is.
	content, ok := e, f.typ == "file"
	if f.typ == "link" {
		if c, err := sys.Stat(in.path); err == nil && !isDir(c) {
			content, ok = c, true
		}
	}
	// Reading the version of a cloud-only placeholder would download it, so that is left to the checksum, which is asked for.
	if ok && hasVersion(in.path) && content.Attrs&attrRemote != 0 {
		task.Log("No version read: %s is offline or only in the cloud", in.path)
	} else if ok && hasVersion(in.path) {
		if f.fileVersion, f.productVersion, err = sys.Version(in.path); err != nil {
			f.fileVersion, f.productVersion = "", ""
			task.Warning(fmt.Sprintf("read the version of %s: %v", in.path, err))
		}
	}
	if in.checksum != "none" {
		if !ok {
			task.Log("No checksum: %s is not a file, or is a link to no file", in.path)
		} else if f.checksum, err = sum(sys, in, content.Size); err != nil {
			return facts{}, err
		}
	}
	return f, nil
}

func isDir(e entry) bool { return e.Mode.IsDir() || e.Attrs&attrDirectory != 0 }

func hasVersion(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".exe" || ext == ".dll"
}

func rfc3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// sum streams the file through the hash, never reading more than maxSize+1 bytes, also when it grows meanwhile.
func sum(sys system, in inputs, size int64) (string, error) {
	tooBig := func(n int64) error {
		return fmt.Errorf("the file %s is %d bytes or more, larger than the input maxSize %d; raise maxSize or set checksum to none", in.path, n, in.maxSize)
	}
	max := int64(in.maxSize)
	if size > max {
		return "", tooBig(size)
	}
	var h hash.Hash
	switch in.checksum {
	case "sha256":
		h = sha256.New()
	case "sha1":
		h = sha1.New()
	default:
		h = md5.New()
	}
	rc, err := sys.Open(in.path)
	if err != nil {
		return "", fmt.Errorf("open %s for the checksum: %w", in.path, err)
	}
	defer rc.Close()
	n, err := io.Copy(h, io.LimitReader(rc, max+1))
	if err != nil {
		return "", fmt.Errorf("read %s for the checksum: %w", in.path, err)
	}
	if n > max {
		return "", tooBig(n)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
