// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/checksum"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// outputs are every output the task sets besides changed, in the order it sets them.
var outputs = []string{"exists", "type", "size", "mode", "owner", "group", "uid", "gid", "mtime", "linkTarget", "checksum",
	"mimeType", "charset", "attrFlags", "attributes", "selinuxContext"}

type opts struct {
	path          string
	follow        bool
	algo          string // none or one of checksum.Algos
	maxSize       int64
	failIfMissing bool
	mime          bool
	attributes    bool
	selinux       bool
}

func run(r *task.Run) error {
	o, err := readInputs()
	if err != nil {
		return err
	}
	facts, err := stat(o)
	if err != nil {
		return err
	}
	for _, k := range outputs {
		task.SetOutput(k, facts[k])
	}
	return nil
}

// readInputs checks every input before the path is read.
func readInputs() (opts, error) {
	var o opts
	path, err := task.Required("path")
	if err != nil {
		return o, err
	}
	if strings.ContainsFunc(path, func(c rune) bool { return c < 0x20 || c == 0x7f }) {
		return o, fmt.Errorf("the input path %q must be one line without control characters", path)
	}
	if !filepath.IsAbs(path) || slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "..") {
		return o, fmt.Errorf("the input path %q must be an absolute path without .. parts", path)
	}
	o.path = path
	follow, set, err := task.Bool("follow")
	if err != nil {
		return o, err
	}
	o.follow = follow || !set
	if o.algo, err = task.Choice("checksum", append([]string{"none"}, checksum.Algos...)...); err != nil {
		return o, err
	}
	if o.algo == "" {
		o.algo = "none"
	}
	n, err := task.Int("maxSize", 1<<30)
	if err != nil {
		return o, err
	}
	if n < 1 {
		return o, fmt.Errorf("the input maxSize is %d; it must be 1 or more bytes", n)
	}
	o.maxSize = int64(n)
	if o.failIfMissing, _, err = task.Bool("failIfMissing"); err != nil {
		return o, err
	}
	if o.mime, _, err = task.Bool("getMime"); err != nil {
		return o, err
	}
	if o.attributes, _, err = task.Bool("getAttributes"); err != nil {
		return o, err
	}
	if o.selinux, _, err = task.Bool("getSelinuxContext"); err != nil {
		return o, err
	}
	return o, nil
}

// stat reads the facts about o.path; a missing path gives exists=false and nothing else, unless failIfMissing.
func stat(o opts) (map[string]string, error) {
	f := map[string]string{"exists": "false"}
	lfi, err := os.Lstat(o.path)
	if errors.Is(err, fs.ErrNotExist) {
		return missing(o, f, o.path+" does not exist")
	} else if err != nil {
		return nil, err
	}
	fi := lfi
	if lfi.Mode()&fs.ModeSymlink != 0 {
		if f["linkTarget"], err = os.Readlink(o.path); err != nil {
			return nil, err
		}
		if o.follow {
			if fi, err = os.Stat(o.path); errors.Is(err, fs.ErrNotExist) {
				return missing(o, map[string]string{"exists": "false"}, fmt.Sprintf("%s is a link to %s, which does not exist", o.path, f["linkTarget"]))
			} else if err != nil {
				return nil, err
			}
		}
	}
	f["exists"] = "true"
	f["type"] = kind(fi.Mode())
	f["size"] = strconv.FormatInt(fi.Size(), 10)
	f["mode"] = fmt.Sprintf("%04o", octal(fi.Mode()))
	f["mtime"] = fi.ModTime().UTC().Format(time.RFC3339)
	if uid, gid, ok := textfile.Owner(fi); ok {
		f["uid"], f["gid"] = strconv.Itoa(uid), strconv.Itoa(gid)
		f["owner"], f["group"] = f["uid"], f["gid"]
		if u, err := user.LookupId(f["uid"]); err == nil {
			f["owner"] = u.Username
		}
		if g, err := user.LookupGroupId(f["gid"]); err == nil {
			f["group"] = g.Name
		}
	}
	switch {
	case o.algo == "none":
	case !fi.Mode().IsRegular():
		task.Log("No checksum: %s is a %s, not a file", o.path, f["type"])
	case fi.Size() > o.maxSize:
		return nil, tooBig(o, fi.Size())
	default:
		if f["checksum"], err = sum(o); err != nil {
			return nil, err
		}
	}
	if o.mime {
		if f["mimeType"], f["charset"], err = mime(o.path, fi); err != nil {
			return nil, err
		}
	}
	if o.attributes {
		f["attrFlags"], f["attributes"] = attributes(o.path, fi)
	}
	if o.selinux {
		f["selinuxContext"] = selinuxContext(o.path, o.follow)
	}
	task.Log("%s: %s, %s bytes, mode %s, owner %s:%s", o.path, f["type"], f["size"], f["mode"], f["owner"], f["group"])
	return f, nil
}

func missing(o opts, f map[string]string, msg string) (map[string]string, error) {
	if o.failIfMissing {
		return nil, errors.New(msg)
	}
	task.Log("%s", msg)
	return f, nil
}

func tooBig(o opts, size int64) error {
	return fmt.Errorf("%s is %d bytes, more than maxSize (%d): raise maxSize or set checksum to none", o.path, size, o.maxSize)
}

// sum streams the file through the hash, reading at most maxSize+1 bytes in case it grew since the stat.
func sum(o opts) (string, error) {
	file, err := os.Open(o.path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	h, err := checksum.New(o.algo)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(h, io.LimitReader(file, o.maxSize+1))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", o.path, err)
	}
	if n > o.maxSize {
		return "", tooBig(o, n)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// kind names the type of a path; other covers what Go cannot name, which a Linux file system does not make.
func kind(m fs.FileMode) string {
	switch {
	case m&fs.ModeSymlink != 0:
		return "link"
	case m.IsDir():
		return "directory"
	case m&fs.ModeSocket != 0:
		return "socket"
	case m&fs.ModeNamedPipe != 0:
		return "fifo"
	case m&fs.ModeDevice != 0:
		return "device"
	case m.IsRegular():
		return "file"
	}
	return "other"
}

// octal writes Go's mode bits as the octal number chmod takes.
func octal(m fs.FileMode) uint32 {
	n := uint32(m.Perm())
	for bit, flag := range map[uint32]fs.FileMode{0o4000: fs.ModeSetuid, 0o2000: fs.ModeSetgid, 0o1000: fs.ModeSticky} {
		if m&flag != 0 {
			n |= bit
		}
	}
	return n
}

// mime names the content type and character set of a path, as the file tool's --mime-type and --mime-encoding
// do: inode/<kind> for what is not a regular file, and the charset binary for content that is not text.
// shortcut: Go's content sniffing knows fewer types than the file tool (an ELF program is application/octet-stream).
func mime(path string, fi fs.FileInfo) (string, string, error) {
	m := fi.Mode()
	switch {
	case m&fs.ModeSymlink != 0:
		return "inode/symlink", "binary", nil
	case m.IsDir():
		return "inode/directory", "binary", nil
	case m&fs.ModeNamedPipe != 0:
		return "inode/fifo", "binary", nil
	case m&fs.ModeSocket != 0:
		return "inode/socket", "binary", nil
	case m&fs.ModeCharDevice != 0:
		return "inode/chardevice", "binary", nil
	case m&fs.ModeDevice != 0:
		return "inode/blockdevice", "binary", nil
	case !m.IsRegular():
		return "", "", nil
	case fi.Size() == 0:
		return "inode/x-empty", "binary", nil
	}
	file, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer file.Close()
	head := make([]byte, 512)
	n, err := io.ReadFull(file, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", "", fmt.Errorf("read %s for its content type: %w", path, err)
	}
	typ, params, _ := strings.Cut(http.DetectContentType(head[:n]), ";")
	charset := "binary"
	if _, v, ok := strings.Cut(params, "charset="); ok {
		charset = v
	}
	return typ, charset, nil
}

// fileFlags are the inode flags chattr sets, with the letter lsattr shows and a name.
var fileFlags = []struct {
	bit    uint32
	letter byte
	name   string
}{
	{0x1, 's', "secure_deletion"}, {0x2, 'u', "undelete"}, {0x8, 'S', "synchronous_updates"},
	{0x10000, 'D', "synchronous_directory_updates"}, {0x10, 'i', "immutable"}, {0x20, 'a', "append_only"},
	{0x40, 'd', "no_dump"}, {0x80, 'A', "no_atime"}, {0x4, 'c', "compression_requested"}, {0x800, 'E', "encrypted"},
	{0x4000, 'j', "journaled_data"}, {0x1000, 'I', "indexed_directory"}, {0x8000, 't', "no_tailmerging"},
	{0x20000, 'T', "top_of_directory_hierarchies"}, {0x80000, 'e', "extents"}, {0x800000, 'C', "no_cow"},
	{0x2000000, 'x', "dax"}, {0x40000000, 'F', "casefold"}, {0x10000000, 'N', "inline_data"},
	{0x20000000, 'P', "project_hierarchy"}, {0x100000, 'V', "verity"}, {0x400, 'm', "dont_compress"},
}

// decodeFlags turns inode flags into lsattr's letters and a comma-separated list of names.
func decodeFlags(flags uint32) (string, string) {
	var letters []byte
	var names []string
	for _, f := range fileFlags {
		if flags&f.bit != 0 {
			letters = append(letters, f.letter)
			names = append(names, f.name)
		}
	}
	return string(letters), strings.Join(names, ",")
}

// attributes reads the inode flags of a file or folder; other types, and file systems without flags, give none.
func attributes(path string, fi fs.FileInfo) (string, string) {
	if !fi.Mode().IsRegular() && !fi.IsDir() {
		task.Log("No attributes: %s is a %s", path, kind(fi.Mode()))
		return "", ""
	}
	flags, err := inodeFlags(path)
	if err != nil {
		task.Warning(fmt.Sprintf("No attributes for %s: %v", path, err))
		return "", ""
	}
	return decodeFlags(flags)
}

// selinuxContext reads the security.selinux label; a machine without SELinux has none.
func selinuxContext(path string, follow bool) string {
	label, err := xattr(path, "security.selinux", follow)
	if err != nil {
		task.Log("No SELinux context for %s: %v", path, err)
		return ""
	}
	return strings.TrimRight(label, "\x00")
}
