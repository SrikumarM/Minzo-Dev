// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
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

// modeBits are the parts of a mode the mode input sets.
const modeBits = fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

// attrs is the wanted owner, group and mode; -1 and hasMode false mean "leave it".
type attrs struct {
	uid, gid int
	mode     fs.FileMode
	hasMode  bool
}

func run(r *task.Run) error {
	path, err := task.Required("path")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(path) || slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "..") {
		return fmt.Errorf("the input path %q must be an absolute path without .. parts", path)
	}
	state, err := task.Choice("state", "file", "directory", "link", "hard", "absent", "touch")
	if err != nil {
		return err
	}
	if state == "" {
		state = "file"
	}
	var a attrs
	if a.uid, err = lookupID("owner", func(n string) (string, error) {
		u, err := user.Lookup(n)
		if err != nil {
			return "", err
		}
		return u.Uid, nil
	}); err != nil {
		return err
	}
	if a.gid, err = lookupID("group", func(n string) (string, error) {
		g, err := user.LookupGroup(n)
		if err != nil {
			return "", err
		}
		return g.Gid, nil
	}); err != nil {
		return err
	}
	if m := task.Input("mode"); m != "" {
		if a.mode, err = parseMode(m); err != nil {
			return err
		}
		a.hasMode = true
	}
	src := task.Input("src")
	recurse, _, err := task.Bool("recurse")
	if err != nil {
		return err
	}
	force, _, err := task.Bool("force")
	if err != nil {
		return err
	}
	switch {
	case (state == "link" || state == "hard") && src == "":
		return fmt.Errorf("the input src is required when the state is %s", state)
	case state == "hard" && !filepath.IsAbs(src):
		return fmt.Errorf("the input src %q must be an absolute path for a hard link", src)
	case state != "link" && state != "hard" && src != "":
		return errors.New("the input src is only for the states link and hard")
	case recurse && state != "directory":
		return errors.New("the input recurse is only for the state directory")
	case state == "link" && a.hasMode:
		return errors.New("the input mode does not apply to a symbolic link")
	case state == "absent" && (a.uid >= 0 || a.gid >= 0 || a.hasMode):
		return errors.New("owner, group and mode do not apply to the state absent")
	}

	fi, err := os.Lstat(path)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	follow := true
	switch state {
	case "absent":
		if c := filepath.Clean(path); filepath.Dir(c) == c { // the root folder, or the working folder
			return fmt.Errorf("LinuxFile does not remove %s", c)
		}
		if wd, err := os.Getwd(); err == nil {
			if rel, err := filepath.Rel(path, wd); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("LinuxFile does not remove %s, which holds the working folder", path)
			}
		}
		if missing {
			return nil
		}
		return r.Change("remove "+path, func() error { return os.RemoveAll(path) })

	case "file":
		if !missing {
			fi, err = os.Stat(path)
		}
		switch {
		case missing || errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("the file %s does not exist; use the state touch to create it", path)
		case err != nil:
			return err
		case !fi.Mode().IsRegular():
			return fmt.Errorf("%s is not a file", path)
		}

	case "directory":
		if !missing {
			if fi, err = os.Stat(path); err != nil {
				return err
			}
			if !fi.IsDir() {
				return fmt.Errorf("%s exists and is not a folder", path)
			}
			break
		}
		if err := r.Change("create the folder "+path, func() error { return os.MkdirAll(path, 0o755) }); err != nil {
			return err
		}

	case "touch":
		if err := r.Change("touch "+path, func() error { return touch(path) }); err != nil {
			return err
		}

	case "link":
		follow = false
		switch cur, _ := os.Readlink(path); {
		case missing:
			err = r.Change("link "+path+" to "+src, func() error { return os.Symlink(src, path) })
		case fi.Mode()&fs.ModeSymlink != 0 && cur == src:
		case fi.Mode()&fs.ModeSymlink != 0:
			err = r.Change(fmt.Sprintf("point the link %s to %s, not %s", path, src, cur), func() error { return replace(path, func(tmp string) error { return os.Symlink(src, tmp) }) })
		case fi.IsDir() && !force:
			return fmt.Errorf("%s is a folder, not a link", path)
		case !force:
			return fmt.Errorf("%s is a file, not a link; set force to true to replace it", path)
		default:
			err = r.Change("replace "+path+" by a link to "+src, func() error { return forceReplace(path, func(tmp string) error { return os.Symlink(src, tmp) }) })
		}
		if err != nil {
			return err
		}

	case "hard":
		sfi, err := os.Stat(src)
		if err != nil {
			return fmt.Errorf("the link target %s: %w", src, err)
		}
		switch {
		case missing:
			err = r.Change("hard link "+path+" to "+src, func() error { return os.Link(src, path) })
		case os.SameFile(fi, sfi):
		case fi.IsDir() && !force:
			return fmt.Errorf("%s is a folder, not a hard link to %s", path, src)
		case !force:
			return fmt.Errorf("%s is another file than %s; set force to true to replace it", path, src)
		default:
			err = r.Change("replace "+path+" by a hard link to "+src, func() error { return forceReplace(path, func(tmp string) error { return os.Link(src, tmp) }) })
		}
		if err != nil {
			return err
		}
	}

	// A check-only run that would create the path has nothing to read the owner and mode from.
	stat := os.Stat
	if !follow {
		stat = os.Lstat
	}
	if fi, err = stat(path); errors.Is(err, fs.ErrNotExist) && r.CheckOnly {
		return nil
	} else if err != nil {
		return err
	}
	if err := a.apply(r, path, fi, follow); err != nil || !recurse {
		return err
	}
	// WalkDir does not enter a root that is a link, so walk the folder the link points to.
	root, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return a.apply(r, p, info, false)
	})
}

// apply sets the owner and mode of p where they differ from fi; follow false changes a link itself.
func (a attrs) apply(r *task.Run, p string, fi fs.FileInfo, follow bool) error {
	if uid, gid, ok := textfile.Owner(fi); ok && (a.uid >= 0 && uid != a.uid || a.gid >= 0 && gid != a.gid) {
		chown, stat := os.Chown, os.Stat
		if !follow {
			chown, stat = os.Lchown, os.Lstat
		}
		if err := r.Change(fmt.Sprintf("set the owner of %s to %s:%s (was %d:%d)", p, id(a.uid), id(a.gid), uid, gid), func() error { return chown(p, a.uid, a.gid) }); err != nil {
			return err
		}
		// chown clears setuid and setgid on a file, so the mode is compared with the new state.
		if !r.CheckOnly {
			var err error
			if fi, err = stat(p); err != nil {
				return err
			}
		}
	}
	if !a.hasMode || fi.Mode()&fs.ModeSymlink != 0 {
		return nil
	}
	if cur := fi.Mode() & modeBits; cur != a.mode {
		return r.Change(fmt.Sprintf("set the mode of %s to %04o (was %04o)", p, octal(a.mode), octal(cur)), func() error { return os.Chmod(p, a.mode) })
	}
	return nil
}

func id(n int) string {
	if n < 0 {
		return "-"
	}
	return strconv.Itoa(n)
}

// lookupID reads the input name as a number or a name looked up by lookup; -1 when it is empty.
// shortcut: os/user without cgo reads /etc/passwd and /etc/group only, so LDAP or SSSD names need their ids.
func lookupID(name string, lookup func(string) (string, error)) (int, error) {
	v := task.Input(name)
	if v == "" {
		return -1, nil
	}
	if n, err := strconv.Atoi(v); err == nil && n >= 0 {
		return n, nil
	}
	s, err := lookup(v)
	if err != nil {
		return 0, fmt.Errorf("the %s %q does not exist on this machine", name, v)
	}
	return strconv.Atoi(s)
}

// parseMode reads an octal mode such as 0644 or 4755 into Go's mode bits.
func parseMode(s string) (fs.FileMode, error) {
	n, err := strconv.ParseUint(s, 8, 32)
	if err != nil || n > 0o7777 {
		return 0, fmt.Errorf("the input mode %q is not an octal mode such as 0644", s)
	}
	m := fs.FileMode(n & 0o777)
	for bit, flag := range map[uint64]fs.FileMode{0o4000: fs.ModeSetuid, 0o2000: fs.ModeSetgid, 0o1000: fs.ModeSticky} {
		if n&bit != 0 {
			m |= flag
		}
	}
	return m, nil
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

// touch sets the times of path, and creates it as an empty file first only when it is missing, so an
// existing folder or read-only file is touched too.
func touch(path string) error {
	now := time.Now()
	if err := os.Chtimes(path, now, now); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Chtimes(path, now, now)
}

// replace makes a new entry next to path with mk, then renames it over path, so path is never missing.
func replace(path string, mk func(tmp string) error) error {
	tmp := filepath.Join(filepath.Dir(path), fmt.Sprintf(".%s.%d.tmp", filepath.Base(path), os.Getpid()))
	if err := mk(tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// forceReplace is replace for force: rename cannot put a link over a folder, so an empty folder is removed first.
func forceReplace(path string, mk func(tmp string) error) error {
	if fi, err := os.Lstat(path); err == nil && fi.IsDir() {
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("only an empty folder can be replaced: %w", err)
		}
	}
	return replace(path, mk)
}
