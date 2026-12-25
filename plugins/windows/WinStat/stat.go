// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/checksum"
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
	Resolve(path string) (string, error)                   // the real path, every link and junction followed
	DirSize(path string) (int64, error)                    // the bytes of every file under the folder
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
	follow         bool
	getSize        string // "" keeps the default: the size of a file only; "true" adds a folder's; "false" sets none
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
	if in.checksum, err = task.Choice("checksum", "none", "sha256", "sha1", "md5", "sha384", "sha512"); err != nil {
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
	if in.follow, _, err = task.Bool("follow"); err != nil {
		return in, err
	}
	getSize, set, err := task.Bool("getSize")
	if err != nil {
		return in, err
	}
	if set {
		in.getSize = fmt.Sprint(getSize)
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
	var err error
	if in.follow {
		real, rerr := sys.Resolve(in.path)
		switch {
		case rerr == nil:
			if real != in.path {
				task.Log("Following %s to %s", in.path, real)
			}
			in.path = real
		case !errors.Is(rerr, fs.ErrNotExist):
			return facts{}, fmt.Errorf("follow %s: %w", in.path, rerr)
		}
		err = rerr
	}
	var e entry
	if err == nil {
		e, err = sys.Lstat(in.path)
	}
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
	switch {
	case in.getSize == "false":
	case f.typ == "file":
		f.size = strconv.FormatInt(e.Size, 10)
	case f.typ == "directory" && in.getSize == "true":
		n, err := sys.DirSize(in.path)
		if err != nil {
			return facts{}, fmt.Errorf("add up the size of %s: %w", in.path, err)
		}
		f.size = strconv.FormatInt(n, 10)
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
	h, err := checksum.New(in.checksum)
	if err != nil {
		return "", err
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
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// dirSize adds up the sizes of the regular files under root. Links and junctions are not followed, so a file
// is counted once and a loop cannot make the walk endless. What cannot be read below root is left out with a
// warning, as a profile or system folder often holds such folders; root itself failing fails.
func dirSize(root string) (int64, error) {
	var n int64
	skipped := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil && p == root {
			return err
		}
		if err != nil {
			skipped++
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			fi, err := d.Info()
			if err != nil {
				return err
			}
			n += fi.Size()
		}
		return nil
	})
	if skipped > 0 && err == nil {
		task.Warning(fmt.Sprintf("the size of %s leaves out %d files or folders that could not be read", root, skipped))
	}
	return n, err
}
