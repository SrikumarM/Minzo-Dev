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

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// modeBits are the parts of a mode the mode input sets.
const modeBits = fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

// attrs is the wanted owner, group, mode, chattr flags and SELinux context; -1, false, nil and "" mean "leave it".
type attrs struct {
	uid, gid int
	mode     fs.FileMode
	hasMode  bool
	flags    *flagSpec
	se       [4]string // SELinux user, role, type and level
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
	if a.flags, err = parseFlags(task.Input("attributes")); err != nil {
		return err
	}
	if a.se, err = readLabel(); err != nil {
		return err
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
	follow, set, err := task.Bool("follow")
	if err != nil {
		return err
	}
	follow = follow || !set
	atime, err := readStamp("accessTime", state == "touch")
	if err != nil {
		return err
	}
	mtime, err := readStamp("modificationTime", state == "touch")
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
	case state == "link" && a.flags != nil:
		return errors.New("the input attributes does not apply to a symbolic link")
	case state == "absent" && (a.uid >= 0 || a.gid >= 0 || a.hasMode || a.flags != nil || a.se != [4]string{} || atime.set() || mtime.set()):
		return errors.New("owner, group, mode, attributes, the SELinux context and the times do not apply to the state absent")
	}

	fi, err := os.Lstat(path)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return err
	}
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
		if !missing && follow {
			fi, err = os.Stat(path)
		}
		switch {
		case missing || errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("the file %s does not exist; use the state touch to create it", path)
		case err != nil:
			return err
		case fi.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s is a symbolic link; set follow to true to work on what it points to", path)
		case !fi.Mode().IsRegular():
			return fmt.Errorf("%s is not a file", path)
		}

	case "directory":
		if !missing {
			if fi.Mode()&fs.ModeSymlink != 0 && !follow {
				return fmt.Errorf("%s is a symbolic link; set follow to true to work on what it points to", path)
			}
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
		dangling := false // a link whose target is missing: with follow, the target is created
		if !missing && follow && fi.Mode()&fs.ModeSymlink != 0 {
			_, err := os.Stat(path)
			dangling = errors.Is(err, fs.ErrNotExist)
		}
		if missing || dangling {
			what := "create the file " + path
			if dangling {
				what = "create the file the link " + path + " points to"
			}
			if err := r.Change(what, func() error { return create(path, dangling) }); err != nil {
				return err
			}
		}

	case "link":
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
	// The state link and follow false work on the path itself; else on what a link at the path points to.
	p := path
	if fi, err = os.Lstat(p); err == nil && follow && state != "link" {
		if p, err = filepath.EvalSymlinks(path); err == nil {
			fi, err = os.Lstat(p)
		}
	}
	if errors.Is(err, fs.ErrNotExist) && r.CheckOnly {
		return nil
	} else if err != nil {
		return err
	}
	if err := setStamps(r, p, fi, atime, mtime); err != nil {
		return err
	}
	if err := a.apply(r, p, fi); err != nil || !recurse {
		return err
	}
	// Links inside are changed themselves, never followed, so the walk stays in the folder.
	return filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err != nil || q == p {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return a.apply(r, q, info)
	})
}

// apply sets the owner, mode, SELinux context and chattr flags of p where they differ from fi.
// A link at p is changed itself: the owner and context only.
func (a attrs) apply(r *task.Run, p string, fi fs.FileInfo) error {
	if uid, gid, ok := textfile.Owner(fi); ok && (a.uid >= 0 && uid != a.uid || a.gid >= 0 && gid != a.gid) {
		if err := r.Change(fmt.Sprintf("set the owner of %s to %s:%s (was %d:%d)", p, id(a.uid), id(a.gid), uid, gid), func() error { return rootErr(os.Lchown(p, a.uid, a.gid)) }); err != nil {
			return err
		}
		// chown clears setuid and setgid on a file, so the mode is compared with the new state.
		if !r.CheckOnly {
			var err error
			if fi, err = os.Lstat(p); err != nil {
				return err
			}
		}
	}
	if cur := fi.Mode() & modeBits; a.hasMode && fi.Mode()&fs.ModeSymlink == 0 && cur != a.mode {
		if err := r.Change(fmt.Sprintf("set the mode of %s to %04o (was %04o)", p, octal(a.mode), octal(cur)), func() error { return rootErr(os.Chmod(p, a.mode)) }); err != nil {
			return err
		}
	}
	if err := a.setLabel(r, p); err != nil {
		return err
	}
	// Flags only on files and folders: opening a device or a pipe to read them could have side effects.
	if a.flags == nil || !fi.Mode().IsRegular() && !fi.IsDir() {
		return nil
	}
	cur, err := getFlags(p)
	switch {
	case errors.Is(err, errUnsupported):
		warnOnce("The file system has no chattr attributes; the input attributes is left out")
		return nil
	case err != nil:
		return fmt.Errorf("read the attributes of %s: %w", p, err)
	}
	if want := a.flags.apply(cur); want != cur {
		return r.Change(fmt.Sprintf("set the attributes of %s to %s (was %s)", p, letters(want), letters(cur)), func() error { return rootErr(setFlags(p, want)) })
	}
	return nil
}

// setLabel sets the SELinux context of p where the inputs ask and it differs.
func (a attrs) setLabel(r *task.Run, p string) error {
	if a.se == [4]string{} {
		return nil
	}
	cur, err := getLabel(p)
	if errors.Is(err, errUnsupported) {
		warnOnce("SELinux is not enabled on this machine; seuser, serole, setype and selevel are left out")
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the SELinux context of %s: %w", p, err)
	}
	parts := strings.SplitN(cur, ":", 4)
	for len(parts) < 4 {
		parts = append(parts, "")
	}
	for i, v := range a.se {
		if v != "" {
			parts[i] = v
		}
	}
	if want := strings.TrimSuffix(strings.Join(parts, ":"), ":"); want != cur {
		return r.Change(fmt.Sprintf("set the SELinux context of %s to %s (was %s)", p, want, cur), func() error { return rootErr(setLabel(p, want)) })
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

// create makes path an empty file. Unless follow, O_EXCL never follows a link put there meanwhile.
func create(path string, follow bool) error {
	flag := os.O_CREATE | os.O_WRONLY
	if !follow {
		flag |= os.O_EXCL
	}
	f, err := os.OpenFile(path, flag, 0o644)
	if err != nil {
		return rootErr(err)
	}
	return f.Close()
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
