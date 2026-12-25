// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

const flagInherited = 0x10 // INHERITED_ACE: the entry came from a parent

// ace is one entry of an access list. Raw holds the whole entry as read for a type other than allow
// or deny (object, callback or conditional entries), which this task writes back unchanged.
type ace struct {
	Type  byte
	Flags byte
	Mask  uint32
	SID   string
	Raw   []byte
}

func (a ace) inherited() bool { return a.Flags&flagInherited != 0 }

// security is the access list of a file or folder. NullDACL is an object with no access list at all,
// which lets everyone in; Protected is an access list that does not inherit.
type security struct {
	Protected bool
	NullDACL  bool
	Entries   []ace
}

// objects reads and writes access lists. SetDACL gets the explicit entries only; Windows adds the
// inherited ones itself unless protected.
type objects interface {
	Get(path string) (security, error)
	SetDACL(path string, explicit []ace, protected bool) error
}

func run(r *task.Run, o objects) error {
	path, err := task.Required("path")
	if err != nil {
		return err
	}
	if err := check.Path("path", path); err != nil {
		return err
	}
	if c := filepath.Clean(path); filepath.Dir(c) == c {
		return fmt.Errorf("the input path is %q; a drive or share root is refused", path)
	}
	state, err := task.Choice("state", "absent", "present")
	if err != nil {
		return err
	}
	reorganize, _, err := task.Bool("reorganize")
	if err != nil {
		return err
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("the input path %q does not exist", path)
	}
	if err != nil {
		return err
	}
	if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return fmt.Errorf("the input path %q is a link or junction; give the real file or folder", path)
	}

	cur, err := o.Get(path)
	if err != nil {
		return err
	}
	on := state == "present"
	if cur.Protected != on {
		task.Log("Inheritance of %s is already %s", path, map[bool]string{true: "on", false: "off"}[on])
		return nil
	}
	if cur.NullDACL {
		return fmt.Errorf("%s has no access list, which lets everyone in; this task does not replace it with one", path)
	}
	var explicit, inherited []ace
	for _, e := range cur.Entries {
		if e.inherited() {
			inherited = append(inherited, e)
		} else {
			explicit = append(explicit, e)
		}
	}

	if on {
		what := "turn inheritance on for " + path
		if reorganize {
			what += ", then remove its own entries that repeat an inherited one"
		}
		return r.Change(what, func() error {
			if err := o.SetDACL(path, explicit, false); err != nil || !reorganize {
				return err
			}
			// Only now does Windows tell which entries the parent gives.
			now, err := o.Get(path)
			if err != nil {
				return err
			}
			kept, n := dedupe(now.Entries)
			if n == 0 {
				return nil
			}
			task.Log("Removing %d own entries of %s that repeat an inherited one", n, path)
			return o.SetDACL(path, kept, false)
		})
	}

	what := fmt.Sprintf("turn inheritance off for %s, removing the %d inherited entries", path, len(inherited))
	if reorganize {
		what = fmt.Sprintf("turn inheritance off for %s, keeping the %d inherited entries as its own", path, len(inherited))
		for _, e := range inherited {
			e.Flags &^= flagInherited
			explicit = append(explicit, e)
		}
	}
	// An empty access list shuts everyone out but the owner; refuse it rather than lock the path.
	if len(explicit) == 0 {
		hint := fmt.Sprintf("set reorganize=true to keep the %d inherited entries as its own, or add explicit entries first", len(inherited))
		if reorganize {
			hint = "it inherits no entries to keep; add explicit entries first"
		}
		return fmt.Errorf("turning inheritance off for %s with the inputs state=absent and reorganize=%t would leave its access list "+
			"with no entries, shutting everyone out; %s", path, reorganize, hint)
	}
	return r.Change(what, func() error { return o.SetDACL(path, explicit, true) })
}

// dedupe drops the explicit entries that an inherited entry repeats: same type, account, rights and
// inheritance flags. It returns the explicit entries kept and how many were dropped.
func dedupe(entries []ace) ([]ace, int) {
	var inherited, kept []ace
	for _, e := range entries {
		if e.inherited() {
			inherited = append(inherited, e)
		}
	}
	n := 0
	for _, e := range entries {
		if e.inherited() {
			continue
		}
		dup := false
		for _, i := range inherited {
			if e.Type == i.Type && e.SID == i.SID && e.Mask == i.Mask && e.Flags == i.Flags&^flagInherited && e.Raw == nil && i.Raw == nil {
				dup = true
				break
			}
		}
		if dup {
			n++
		} else {
			kept = append(kept, e)
		}
	}
	return kept, n
}
