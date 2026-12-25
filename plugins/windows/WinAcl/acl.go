// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// ACE types and flags as Windows stores them.
const (
	typeAllow = 0
	typeDeny  = 1

	flagObject      = 0x01 // OBJECT_INHERIT_ACE: files below inherit it
	flagContainer   = 0x02 // CONTAINER_INHERIT_ACE: folders below inherit it
	flagNoPropagate = 0x04 // NO_PROPAGATE_INHERIT_ACE: only the first level below inherits it
	flagInheritOnly = 0x08 // INHERIT_ONLY_ACE: it does not apply to the folder itself
	flagInherited   = 0x10 // INHERITED_ACE: it came from a parent

	synchronize = 0x100000
)

// ace is one entry of an access list. Raw holds the whole entry as read for a type other than
// allow or deny (object, callback or conditional entries), which this task writes back unchanged.
type ace struct {
	Type  byte
	Flags byte
	Mask  uint32
	SID   string
	Raw   []byte
}

func (a ace) inherited() bool { return a.Flags&flagInherited != 0 }

// uninherit makes a copied inherited entry explicit. A raw entry (object, callback or conditional) is written
// from its bytes, so the flag is cleared there too (byte 1 of the ACE header); else Windows would still read it
// as inherited and could drop it from the protected list.
func uninherit(e ace) ace {
	e.Flags &^= flagInherited
	if len(e.Raw) > 1 {
		e.Raw = bytes.Clone(e.Raw)
		e.Raw[1] &^= flagInherited
	}
	return e
}

func sameACE(a, b ace) bool {
	return a.Type == b.Type && a.Flags == b.Flags && a.Mask == b.Mask && a.SID == b.SID && bytes.Equal(a.Raw, b.Raw)
}

// security is the owner and access list of a file or folder. NullDACL is an object with no access
// list at all, which lets everyone in; Protected is an access list that does not inherit.
type security struct {
	Owner     string
	Protected bool
	NullDACL  bool
	Entries   []ace
}

// objects reads and writes the security of files and folders. Resolve turns an account name or a SID
// string into a SID string and a name for the log. SetDACL gets the explicit entries only; Windows
// adds the inherited ones itself unless protected.
type objects interface {
	Resolve(account string) (sid, name string, err error)
	Get(path string) (security, error)
	SetDACL(path string, explicit []ace, protected bool) error
	SetOwner(path, sid string) error
}

// rightMasks are the rights as Explorer and icacls write them in an allow entry, SYNCHRONIZE included.
var rightMasks = map[string]uint32{"fullcontrol": 0x1F01FF, "modify": 0x1301BF, "readandexecute": 0x1200A9,
	"listdirectory": 0x100001, "read": 0x120089, "write": 0x100116, "delete": 0x110000}

// parseRights joins the rights into one mask. A deny entry leaves SYNCHRONIZE out unless it denies
// everything, as denying it breaks opening the file at all; a hex mask is taken as written.
func parseRights(items []string, deny bool) (uint32, error) {
	var mask, hexMask uint32
	for _, it := range items {
		if m, ok := rightMasks[strings.ToLower(it)]; ok {
			mask |= m
			continue
		}
		h, ok := strings.CutPrefix(strings.ToLower(it), "0x")
		n, err := strconv.ParseUint(h, 16, 32)
		if !ok || err != nil || n == 0 {
			return 0, fmt.Errorf("the input rights holds %q, not one of FullControl, Modify, ReadAndExecute, ListDirectory, Read, Write, Delete or a hex mask such as 0x1200a9", it)
		}
		hexMask |= uint32(n)
	}
	if deny && mask != rightMasks["fullcontrol"] {
		mask &^= synchronize
	}
	return mask | hexMask, nil
}

// checkAccount allows name, .\name, DOMAIN\name, name@domain and SID strings such as S-1-5-32-545.
func checkAccount(input, v string) error {
	if err := check.Line(input, v); err != nil {
		return err
	}
	bad := fmt.Errorf(`the input %s is %q, not an account such as builder, .\builder, CONTOSO\builder or BUILTIN\Users, nor a SID such as S-1-5-32-545`, input, v)
	parts := strings.Split(v, `\`)
	if len(v) > 256 || len(parts) > 2 || strings.HasPrefix(v, "-") || strings.ContainsAny(v, `/[]:|<>+=;?*,"`) {
		return bad
	}
	for _, p := range parts {
		if p == "" || p != strings.TrimSpace(p) {
			return bad
		}
	}
	if strings.Trim(parts[len(parts)-1], ". ") == "" {
		return bad
	}
	return nil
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
		return fmt.Errorf("the input path is %q; changing the access of a drive or share root is refused", path)
	}
	user := task.Input("user")
	if user != "" {
		if err := checkAccount("user", user); err != nil {
			return err
		}
	}
	owner := task.Input("owner")
	if owner != "" {
		if err := checkAccount("owner", owner); err != nil {
			return err
		}
	}
	typ, err := task.Choice("type", "allow", "deny")
	if err != nil {
		return err
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	inherit, err := task.Choice("inherit", "none", "containers", "objects", "both")
	if err != nil {
		return err
	}
	propagation, err := task.Choice("propagation", "none", "noPropagate", "inheritOnly")
	if err != nil {
		return err
	}
	inheritance, err := task.Choice("inheritance", "keep", "enable", "disableCopy", "disableRemove")
	if err != nil {
		return err
	}
	follow, _, err := task.Bool("follow")
	if err != nil {
		return err
	}
	rights := task.List("rights")
	if err := check.Line("rights", strings.Join(rights, ",")); err != nil {
		return err
	}
	deny := typ == "deny"
	mask, err := parseRights(rights, deny)
	if err != nil {
		return err
	}
	if propagation == "" {
		propagation = "none"
	}
	if inheritance == "" {
		inheritance = "keep"
	}

	switch {
	case user == "" && owner == "" && inheritance == "keep":
		return errors.New("nothing to manage: give the input user, owner or inheritance")
	case user == "" && (len(rights) > 0 || inherit != "" || propagation != "none"):
		return errors.New("the inputs rights, inherit and propagation need the input user")
	case user != "" && state != "absent" && len(rights) == 0:
		return errors.New("the input rights is required to give the user access")
	case state == "absent" && (len(rights) > 0 || inherit != "" || propagation != "none"):
		return errors.New("the inputs rights, inherit and propagation do not apply to the state absent, which removes every explicit entry of the user and type")
	case inherit == "none" && propagation != "none":
		return fmt.Errorf("the input propagation %s needs the input inherit set to containers, objects or both", propagation)
	}

	if follow {
		if path, err = resolve(path); err != nil {
			return err
		}
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("the input path %q does not exist", path)
	}
	if err != nil {
		return err
	}
	if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return fmt.Errorf("the input path %q is a link or junction; give the real file or folder, or set follow to true", path)
	}
	if !fi.IsDir() && (inherit != "" && inherit != "none" || propagation != "none") {
		return fmt.Errorf("the inputs inherit and propagation apply to folders only; %s is a file", path)
	}
	var flags byte
	switch inherit {
	case "", "both":
		if fi.IsDir() {
			flags = flagObject | flagContainer
		}
	case "containers":
		flags = flagContainer
	case "objects":
		flags = flagObject
	}
	flags |= map[string]byte{"noPropagate": flagNoPropagate, "inheritOnly": flagInheritOnly}[propagation]

	// Both accounts are looked up before any change, so a misspelt owner fails the step with nothing changed.
	var sid, name, ownerSID, ownerName string
	if user != "" {
		if sid, name, err = o.Resolve(user); err != nil {
			return fmt.Errorf("the input user %q: %w", user, err)
		}
	}
	if owner != "" {
		if ownerSID, ownerName, err = o.Resolve(owner); err != nil {
			return fmt.Errorf("the input owner %q: %w", owner, err)
		}
	}
	cur, err := o.Get(path)
	if err != nil {
		return err
	}

	var explicit, inherited []ace
	for _, e := range cur.Entries {
		if e.inherited() {
			inherited = append(inherited, e)
		} else {
			explicit = append(explicit, e)
		}
	}
	before := slices.Clone(explicit)
	protected := cur.Protected
	var notes []string
	switch {
	case inheritance == "enable" && protected:
		protected = false
		notes = append(notes, "turn inheritance on")
	case inheritance == "disableCopy" && !protected:
		protected = true
		for _, e := range inherited {
			explicit = append(explicit, uninherit(e))
		}
		notes = append(notes, fmt.Sprintf("turn inheritance off, keeping the %d inherited entries as explicit ones", len(inherited)))
	case inheritance == "disableRemove" && !protected:
		protected = true
		notes = append(notes, fmt.Sprintf("turn inheritance off, removing the %d inherited entries", len(inherited)))
	}
	wantType := byte(typeAllow)
	if deny {
		wantType = typeDeny
	}
	if user != "" && state == "absent" {
		n := len(explicit)
		explicit = slices.DeleteFunc(explicit, func(e ace) bool { return e.Type == wantType && e.SID == sid })
		if n > len(explicit) {
			notes = append(notes, fmt.Sprintf("remove the %d explicit %s entries of %s", n-len(explicit), typ, name))
		}
	} else if user != "" {
		var note string
		explicit, note = setACE(explicit, ace{Type: wantType, Flags: flags, Mask: mask, SID: sid}, name, typ)
		if note != "" {
			notes = append(notes, note)
		}
	}
	if protected != cur.Protected || !slices.EqualFunc(explicit, before, sameACE) {
		if cur.NullDACL {
			return fmt.Errorf("%s has no access list, which lets everyone in; this task does not replace it with one", path)
		}
		if err := r.Change(fmt.Sprintf("change the access list of %s: %s", path, strings.Join(notes, "; ")),
			func() error { return o.SetDACL(path, explicit, protected) }); err != nil {
			return err
		}
	} else if user != "" || inheritance != "keep" {
		task.Log("The access list of %s is already as wanted", path)
	}

	if owner != "" {
		if ownerSID == cur.Owner {
			task.Log("The owner of %s is already %s", path, ownerName)
			return nil
		}
		return r.Change(fmt.Sprintf("set the owner of %s to %s (it is %s)", path, ownerName, cur.Owner),
			func() error { return o.SetOwner(path, ownerSID) })
	}
	return nil
}

// setACE makes want the one explicit entry of its SID, type and flags: an entry with other rights
// gets exactly the wanted ones, duplicates are merged into it, and a new deny goes before the allow
// entries. Entries of the same SID with other flags are left as they are.
func setACE(explicit []ace, want ace, name, typ string) ([]ace, string) {
	match := func(e ace) bool {
		return e.Raw == nil && e.Type == want.Type && e.SID == want.SID && e.Flags == want.Flags
	}
	i := slices.IndexFunc(explicit, match)
	if i < 0 {
		at := len(explicit)
		if want.Type == typeDeny {
			at = slices.IndexFunc(explicit, func(e ace) bool { return e.Type != typeDeny })
			if at < 0 {
				at = len(explicit)
			}
		}
		return slices.Insert(explicit, at, want), fmt.Sprintf("add a %s entry for %s with rights 0x%x and flags 0x%x", typ, name, want.Mask, want.Flags)
	}
	old := explicit[i].Mask
	rest := slices.DeleteFunc(slices.Clone(explicit[i+1:]), match)
	if old == want.Mask && len(rest) == len(explicit)-i-1 {
		return explicit, ""
	}
	out := append(slices.Clone(explicit[:i]), want)
	out = append(out, rest...)
	return out, fmt.Sprintf("set the %s entry of %s with flags 0x%x from rights 0x%x to 0x%x", typ, name, want.Flags, old, want.Mask)
}

// resolve follows every link and junction in path to the real file or folder, and checks that one as the input
// path is checked, so a link cannot lead the change to a drive root or a device.
func resolve(path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("the input path %q does not exist, or is a link to nothing", path)
	}
	if err != nil {
		return "", fmt.Errorf("follow the input path %q: %w", path, err)
	}
	if err := check.Path("path", real); err != nil {
		return "", fmt.Errorf("the input path %q leads to %q, which is refused: %w", path, real, err)
	}
	if c := filepath.Clean(real); filepath.Dir(c) == c {
		return "", fmt.Errorf("the input path %q leads to %q; changing the access of a drive or share root is refused", path, real)
	}
	if real != path {
		task.Log("Following %s to %s", path, real)
	}
	return real, nil
}
