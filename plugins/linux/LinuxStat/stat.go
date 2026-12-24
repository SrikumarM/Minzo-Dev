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
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// outputs are every output the task sets besides changed, in the order it sets them.
var outputs = []string{"exists", "type", "size", "mode", "owner", "group", "uid", "gid", "mtime", "linkTarget", "checksum"}

var hashes = map[string]func() hash.Hash{"sha256": sha256.New, "sha1": sha1.New, "md5": md5.New}

type opts struct {
	path          string
	follow        bool
	algo          string // none, sha256, sha1 or md5
	maxSize       int64
	failIfMissing bool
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
	if o.algo, err = task.Choice("checksum", "none", "sha256", "sha1", "md5"); err != nil {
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
	h := hashes[o.algo]()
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
