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

// The audit entry type and the header flags as Windows stores them.
const (
	typeAudit = 0x02 // SYSTEM_AUDIT_ACE_TYPE

	flagObject      = 0x01 // OBJECT_INHERIT_ACE: files below inherit it
	flagContainer   = 0x02 // CONTAINER_INHERIT_ACE: folders or subkeys below inherit it
	flagNoPropagate = 0x04 // NO_PROPAGATE_INHERIT_ACE: only the first level below inherits it
	flagInheritOnly = 0x08 // INHERIT_ONLY_ACE: it does not apply to the path itself
	flagInherited   = 0x10 // INHERITED_ACE: it came from a parent
	flagSuccess     = 0x40 // SUCCESSFUL_ACCESS_ACE_FLAG
	flagFailure     = 0x80 // FAILED_ACCESS_ACE_FLAG

	inheritBits = flagObject | flagContainer | flagNoPropagate | flagInheritOnly
	auditBits   = flagSuccess | flagFailure
)

// ace is one entry of a system access list. Raw holds the whole entry as read for a type other than a plain
// audit entry (object, callback, label or resource entries), which this task writes back unchanged.
// Copied from WinAcl, with the audit type.
type ace struct {
	Type  byte
	Flags byte
	Mask  uint32
	SID   string
	Raw   []byte
}

func sameACE(a, b ace) bool {
	return a.Type == b.Type && a.Flags == b.Flags && a.Mask == b.Mask && a.SID == b.SID && bytes.Equal(a.Raw, b.Raw)
}

// sacl is the system access list of a path; Protected is a list that does not inherit. A path with no list
// reads as an empty one.
type sacl struct {
	Protected bool
	Entries   []ace
}

// objects reads and writes the audit entries of files, folders and registry keys. A registry path is given as
// Windows' security functions name keys, such as MACHINE\SOFTWARE\Contoso. Set gets the explicit entries only;
// Windows adds the inherited ones itself unless protected. Set is the only call that changes anything.
type objects interface {
	Resolve(account string) (sid, name string, err error)
	Get(path string, registry bool) (sacl, error)
	Set(path string, registry bool, explicit []ace, protected bool) error
}

type opener func() (objects, error)

// fileRights and keyRights are the named rights, by lower-case name.
var fileRights = map[string]uint32{
	"readdata": 0x1, "listdirectory": 0x1, "writedata": 0x2, "createfiles": 0x2, "appenddata": 0x4, "createdirectories": 0x4,
	"readextendedattributes": 0x8, "writeextendedattributes": 0x10, "executefile": 0x20, "traverse": 0x20,
	"deletesubdirectoriesandfiles": 0x40, "readattributes": 0x80, "writeattributes": 0x100, "write": 0x116,
	"delete": 0x10000, "readpermissions": 0x20000, "read": 0x20089, "readandexecute": 0x200a9, "modify": 0x301bf,
	"changepermissions": 0x40000, "takeownership": 0x80000, "synchronize": 0x100000, "fullcontrol": 0x1f01ff,
}

// keyRights are the KEY_* access rights of registry keys, with the standard rights.
var keyRights = map[string]uint32{
	"queryvalues": 0x1, "setvalue": 0x2, "createsubkey": 0x4, "enumeratesubkeys": 0x8, "notify": 0x10, "createlink": 0x20,
	"delete": 0x10000, "readpermissions": 0x20000, "writekey": 0x20006, "readkey": 0x20019, "executekey": 0x20019,
	"changepermissions": 0x40000, "takeownership": 0x80000, "fullcontrol": 0xf003f,
}

// parseRights joins the rights into one mask; a hex mask is taken as written.
func parseRights(items []string, registry bool) (uint32, error) {
	names, what := fileRights, "a file right such as Read, Write, Modify or FullControl"
	if registry {
		names, what = keyRights, "a registry key right such as ReadKey, WriteKey, SetValue or FullControl"
	}
	var mask uint32
	for _, it := range items {
		if m, ok := names[strings.ToLower(it)]; ok {
			mask |= m
			continue
		}
		h, ok := strings.CutPrefix(strings.ToLower(it), "0x")
		n, err := strconv.ParseUint(h, 16, 32)
		if !ok || err != nil || n == 0 {
			return 0, fmt.Errorf("the input rights holds %q, not %s, nor a hex mask such as 0x1200a9", it, what)
		}
		mask |= uint32(n)
	}
	return mask, nil
}

// parseFlags reads a list input of flag names into header bits. None means no bits and stands alone.
func parseFlags(input string, names map[string]byte, allowNone bool) (bits byte, given bool, err error) {
	items := task.List(input)
	none := false
	for _, it := range items {
		if allowNone && strings.EqualFold(it, "None") {
			none = true
			continue
		}
		var found bool
		for n, b := range names {
			if strings.EqualFold(n, it) {
				bits |= b
				found = true
			}
		}
		if !found {
			var opts []string
			for n := range names {
				opts = append(opts, n)
			}
			slices.Sort(opts)
			if allowNone {
				opts = append(opts, "None")
			}
			return 0, false, fmt.Errorf("the input %s holds %q, not one of %s", input, it, strings.Join(opts, ", "))
		}
	}
	if none && bits != 0 {
		return 0, false, fmt.Errorf("the input %s cannot hold None with other flags", input)
	}
	return bits, len(items) > 0, nil
}

// hives maps a registry root as written in the input to the name Windows' security functions use.
var hives = map[string]string{
	"HKLM": "MACHINE", "HKEY_LOCAL_MACHINE": "MACHINE", "HKCU": "CURRENT_USER", "HKEY_CURRENT_USER": "CURRENT_USER",
	"HKCR": "CLASSES_ROOT", "HKEY_CLASSES_ROOT": "CLASSES_ROOT", "HKU": "USERS", "HKEY_USERS": "USERS",
}

// registryPath turns HKLM:\SOFTWARE\x into MACHINE\SOFTWARE\x. ok is false when p does not start with a hive.
func registryPath(p string) (key string, ok bool, err error) {
	head, rest, _ := strings.Cut(p, `\`)
	hive, known := hives[strings.ToUpper(strings.TrimSuffix(head, ":"))]
	if !known {
		return "", false, nil
	}
	if rest == "" {
		return "", true, fmt.Errorf("the input path is %q; give a key below the hive, as changing the audit entries of a hive root is refused", p)
	}
	for _, seg := range strings.Split(rest, `\`) {
		if seg == "" || seg == "." || seg == ".." || seg != strings.TrimSpace(seg) || len(seg) > 255 {
			return "", true, fmt.Errorf("the input path is %q; a registry key name in it is empty, . or .., has spaces around it or is longer than 255 characters", p)
		}
	}
	return hive + `\` + rest, true, nil
}

// checkAccount allows name, .\name, DOMAIN\name, name@domain and SID strings such as S-1-5-32-545.
// Copied from WinAcl.
func checkAccount(input, v string) error {
	if err := check.Line(input, v); err != nil {
		return err
	}
	bad := fmt.Errorf(`the input %s is %q, not an account such as builder, .\builder, CONTOSO\builder or Everyone, nor a SID such as S-1-1-0`, input, v)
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

func run(r *task.Run, open opener) error {
	path, err := task.Required("path")
	if err != nil {
		return err
	}
	if err := check.Line("path", path); err != nil {
		return err
	}
	key, registry, err := registryPath(path)
	if err != nil {
		return err
	}
	user, err := task.Required("user")
	if err != nil {
		return err
	}
	if err := checkAccount("user", user); err != nil {
		return err
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	present := state != "absent"
	rightsList := task.List("rights")
	if err := check.Line("rights", strings.Join(rightsList, ",")); err != nil {
		return err
	}
	mask, err := parseRights(rightsList, registry)
	if err != nil {
		return err
	}
	inherit, inheritGiven, err := parseFlags("inheritanceFlags", map[string]byte{"ContainerInherit": flagContainer, "ObjectInherit": flagObject}, true)
	if err != nil {
		return err
	}
	propagate, propagateGiven, err := parseFlags("propagationFlags", map[string]byte{"InheritOnly": flagInheritOnly, "NoPropagateInherit": flagNoPropagate}, true)
	if err != nil {
		return err
	}
	audit, auditGiven, err := parseFlags("auditFlags", map[string]byte{"Success": flagSuccess, "Failure": flagFailure}, false)
	if err != nil {
		return err
	}
	switch {
	case present && len(rightsList) == 0:
		return errors.New("the input rights is required with the state present")
	case present && !auditGiven:
		return errors.New("the input auditFlags is required with the state present: Success, Failure or both")
	case propagate != 0 && inheritGiven && inherit == 0:
		return errors.New("the input propagationFlags needs the input inheritanceFlags set to ContainerInherit, ObjectInherit or both")
	}

	isDir := true
	target := key
	if !registry {
		target = path
		if err := check.Path("path", path); err != nil {
			return err
		}
		if c := filepath.Clean(path); filepath.Dir(c) == c {
			return fmt.Errorf("the input path is %q; changing the audit entries of a drive or share root is refused", path)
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
		isDir = fi.IsDir()
		if !isDir && (inherit != 0 || propagate != 0) {
			return fmt.Errorf("the inputs inheritanceFlags and propagationFlags apply to folders and registry keys only; %s is a file", path)
		}
	}
	if !inheritGiven && present {
		switch {
		case registry:
			inherit = flagContainer
		case isDir:
			inherit = flagContainer | flagObject
		}
	}

	o, err := open()
	if err != nil {
		return err
	}
	sid, name, err := o.Resolve(user)
	if err != nil {
		return fmt.Errorf("the input user %q: %w", user, err)
	}
	cur, err := o.Get(target, registry)
	if err != nil {
		return err
	}
	var explicit []ace
	for _, e := range cur.Entries {
		if e.Flags&flagInherited == 0 {
			explicit = append(explicit, e)
		}
	}
	plain := func(e ace) bool { return e.Raw == nil && e.Type == typeAudit && e.SID == sid }
	var next []ace
	var note string
	if present {
		want := ace{Type: typeAudit, Flags: inherit | propagate | audit, Mask: mask, SID: sid}
		match := func(e ace) bool { return plain(e) && e.Flags&inheritBits == want.Flags&inheritBits }
		i := slices.IndexFunc(explicit, match)
		if i < 0 {
			next = append(slices.Clone(explicit), want)
			note = fmt.Sprintf("add an audit entry for %s: %s", name, describe(want))
		} else {
			next = append(slices.Clone(explicit[:i]), want)
			next = append(next, slices.DeleteFunc(slices.Clone(explicit[i+1:]), match)...)
			note = fmt.Sprintf("set the audit entry of %s from %s to %s", name, describe(explicit[i]), describe(want))
		}
	} else {
		gone := func(e ace) bool {
			return plain(e) && (len(rightsList) == 0 || e.Mask == mask) && (!inheritGiven || e.Flags&(flagObject|flagContainer) == inherit) &&
				(!propagateGiven || e.Flags&(flagNoPropagate|flagInheritOnly) == propagate) && (!auditGiven || e.Flags&auditBits == audit)
		}
		next = slices.DeleteFunc(slices.Clone(explicit), gone)
		note = fmt.Sprintf("remove %d audit entries of %s", len(explicit)-len(next), name)
	}
	if slices.EqualFunc(next, explicit, sameACE) {
		task.Log("The audit entries of %s for %s are already as wanted", path, name)
		return nil
	}
	return r.Change(fmt.Sprintf("change the audit entries of %s: %s", path, note),
		func() error { return o.Set(target, registry, next, cur.Protected) })
}

// describe writes an audit entry for the log.
func describe(e ace) string {
	var when []string
	if e.Flags&flagSuccess != 0 {
		when = append(when, "Success")
	}
	if e.Flags&flagFailure != 0 {
		when = append(when, "Failure")
	}
	return fmt.Sprintf("%s of rights 0x%x, inheritance flags 0x%x", strings.Join(when, ","), e.Mask, e.Flags&inheritBits)
}
