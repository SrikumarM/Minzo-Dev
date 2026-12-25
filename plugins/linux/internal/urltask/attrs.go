// SPDX-License-Identifier: Apache-2.0

package urltask

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"strconv"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// modeBits are the parts of a mode the mode input sets.
const modeBits = fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

// Attrs is the wanted owner, group and mode; -1 and hasMode false mean "leave it".
type Attrs struct {
	UID, GID int
	mode     fs.FileMode
	hasMode  bool
}

func (a Attrs) Set() bool { return a.UID >= 0 || a.GID >= 0 || a.hasMode }

// HasMode says whether the mode input is set.
func (a Attrs) HasMode() bool { return a.hasMode }

// ReadAttrs reads the owner, group and mode inputs.
func ReadAttrs() (Attrs, error) {
	a := Attrs{}
	var err error
	if a.UID, err = lookupID("owner", func(n string) (string, error) {
		u, err := user.Lookup(n)
		if err != nil {
			return "", err
		}
		return u.Uid, nil
	}); err != nil {
		return a, err
	}
	if a.GID, err = lookupID("group", func(n string) (string, error) {
		g, err := user.LookupGroup(n)
		if err != nil {
			return "", err
		}
		return g.Gid, nil
	}); err != nil {
		return a, err
	}
	if m := task.Input("mode"); m != "" {
		if a.mode, err = parseMode(m); err != nil {
			return a, err
		}
		a.hasMode = true
	}
	return a, nil
}

// Apply sets the owner and mode of the file p where they differ. A check-only run that did not save a new
// file has nothing to compare, so it does nothing.
func (a Attrs) Apply(r *task.Run, p string) error {
	fi, err := os.Stat(p)
	if errors.Is(err, fs.ErrNotExist) && r.CheckOnly {
		return nil
	}
	if err != nil {
		return err
	}
	if uid, gid, ok := textfile.Owner(fi); ok && (a.UID >= 0 && uid != a.UID || a.GID >= 0 && gid != a.GID) {
		err := r.Change(fmt.Sprintf("set the owner of %s to %s:%s (was %d:%d)", p, id(a.UID), id(a.GID), uid, gid), func() error { return os.Chown(p, a.UID, a.GID) })
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("needs root: run the agent as root to set the owner of %s", p)
		}
		if err != nil {
			return err
		}
		if !r.CheckOnly { // chown clears setuid and setgid, so the mode is compared with the new state
			if fi, err = os.Stat(p); err != nil {
				return err
			}
		}
	}
	if cur := fi.Mode() & modeBits; a.hasMode && cur != a.mode {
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
