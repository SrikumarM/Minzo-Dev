// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// value is a registry value in a form that compares exactly: Type is string, expandstring,
// multistring, dword, qword or binary (or another name for a type this task does not write), and
// Data is the string as stored, the items joined by new lines, a decimal number or lower-case hex.
type value struct{ Type, Data string }

// store is one hive in one registry view. Paths are below the hive root; "" is the root itself.
// Get reports found=false for a value that does not exist.
type store interface {
	KeyExists(path string) (bool, error)
	HasSubkeys(path string) (bool, error)
	Get(path, name string) (v value, found bool, err error)
	CreateKey(path string) error
	Set(path, name string, v value) error
	DeleteValue(path, name string) error
	DeleteKey(path string, recursive bool) error
	Close()
}

// hiveMount is the key under HKLM that the hive input's file is loaded at for the run.
const hiveMount = "MinzoHive"

// loadHive loads a hive file at HKLM\<mount> and returns the call that unloads it; tests replace it.
var loadHive = loadHiveFile

// opener opens hive (HKLM, HKCU, HKCR or HKU) in view 64 or 32; readOnly asks for read rights only.
type opener func(hive, view string, readOnly bool) (store, error)

var hiveNames = map[string]string{"HKLM": "HKLM", "HKEY_LOCAL_MACHINE": "HKLM", "HKCU": "HKCU", "HKEY_CURRENT_USER": "HKCU",
	"HKCR": "HKCR", "HKEY_CLASSES_ROOT": "HKCR", "HKU": "HKU", "HKEY_USERS": "HKU"}

// parsePath splits HKLM:\SOFTWARE\App, HKLM\SOFTWARE\App or HKEY_LOCAL_MACHINE\SOFTWARE\App into its hive and subpath.
func parsePath(p string) (hive, path string, err error) {
	root, rest, _ := strings.Cut(p, `\`)
	hive = hiveNames[strings.ToUpper(strings.TrimSuffix(root, ":"))]
	if hive == "" {
		return "", "", fmt.Errorf("the path %q does not start with HKLM, HKCU, HKCR or HKU", p)
	}
	path = strings.Trim(rest, `\`)
	if path == "" {
		return "", "", fmt.Errorf("the path %q is a bare hive: working on a hive root is refused", p)
	}
	for _, k := range strings.Split(path, `\`) {
		switch {
		case k == "":
			return "", "", fmt.Errorf("the path %q has an empty key name", p)
		case k == "." || k == "..":
			return "", "", fmt.Errorf("the path %q holds a . or .. key name; the registry has no relative paths", p)
		case len(k) > 255:
			return "", "", fmt.Errorf("the path %q has a key name longer than 255 characters", p)
		}
	}
	return hive, path, nil
}

// parseValue turns the data input into the compared form of type typ.
func parseValue(typ, data string) (value, error) {
	switch typ {
	case "string", "expandstring":
		return value{typ, data}, nil
	case "multistring":
		var items []string
		for _, s := range strings.Split(data, "\n") {
			if s = strings.TrimSuffix(s, "\r"); s != "" {
				items = append(items, s)
			}
		}
		return value{typ, strings.Join(items, "\n")}, nil
	case "dword", "qword":
		bits := map[string]int{"dword": 32, "qword": 64}[typ]
		n, err := strconv.ParseUint(strings.TrimSpace(data), 0, bits)
		if err != nil {
			return value{}, fmt.Errorf("the data %q is not a %s: give a number from 0 to %d, in decimal or 0x hex", data, typ, uint64(1)<<bits-1)
		}
		return value{typ, strconv.FormatUint(n, 10)}, nil
	case "binary":
		var b strings.Builder
		for _, f := range strings.FieldsFunc(data, func(r rune) bool { return r == ' ' || r == ',' || r == '\n' || r == '\r' || r == '\t' }) {
			b.WriteString(strings.TrimPrefix(strings.ToLower(f), "0x"))
		}
		raw, err := hex.DecodeString(b.String())
		if err != nil {
			return value{}, fmt.Errorf("the data %q is not hex bytes, such as 01 a2 ff", data)
		}
		return value{typ, hex.EncodeToString(raw)}, nil
	}
	return value{}, fmt.Errorf("the type %q is not one this task writes", typ)
}

func run(r *task.Run, open opener) (err error) {
	p, err := task.Required("path")
	if err != nil {
		return err
	}
	if err := check.Line("path", p); err != nil {
		return err
	}
	hive, path, err := parsePath(p)
	if err != nil {
		return err
	}
	name := task.Input("name")
	if err := check.Line("name", name); err != nil {
		return err
	}
	valueName := name
	if strings.EqualFold(name, "(Default)") {
		valueName = ""
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	typ, err := task.Choice("type", "string", "expandstring", "multistring", "dword", "qword", "binary")
	if err != nil {
		return err
	}
	if typ == "" {
		typ = "string"
	}
	view, err := task.Choice("view", "64", "32")
	if err != nil {
		return err
	}
	if view == "" {
		view = "64"
	}
	recursive, _, err := task.Bool("deleteKeyRecursive")
	if err != nil {
		return err
	}
	deleteKey, set, err := task.Bool("deleteKey")
	if err != nil {
		return err
	}
	deleteKey = deleteKey || !set
	if !deleteKey && (state != "absent" || name != "") {
		return fmt.Errorf("the input deleteKey false applies to the state absent with no value name, where it empties the (Default) value instead of deleting the key")
	}
	hiveFile := task.Input("hive")
	if hiveFile != "" {
		if err := check.Path("hive", hiveFile); err != nil {
			return err
		}
		if first, _, _ := strings.Cut(path, `\`); hive != "HKLM" || !strings.EqualFold(first, hiveMount) {
			return fmt.Errorf("the input hive is loaded at HKLM\\%s, so the input path must be below it, such as HKLM:\\%s\\Software\\App, not %s", hiveMount, hiveMount, p)
		}
		if fi, err := os.Stat(hiveFile); err != nil || !fi.Mode().IsRegular() {
			return fmt.Errorf("the input hive is %q, which is not an existing file", hiveFile)
		}
	}
	// Strings are compared exactly, so only the line break a multi-line box or a YAML block adds at the end is dropped.
	data := strings.TrimRight(os.Getenv("INPUT_DATA"), "\r\n")
	var want value
	if state != "absent" && name != "" {
		if want, err = parseValue(typ, data); err != nil {
			return err
		}
	} else if state != "absent" && data != "" {
		return fmt.Errorf("data is given but no value name: set name to the value's name, or to (Default)")
	} else if data != "" {
		return fmt.Errorf("the input data does not apply to the state absent, which deletes the value or key whatever it holds")
	}

	// A key straight under a hive, such as HKLM\SOFTWARE, HKCR\CLSID or HKCR\.exe, holds the whole machine's settings.
	if state == "absent" && name == "" && deleteKey && !strings.Contains(path, `\`) {
		hint := ""
		if hive == "HKCR" {
			hint = `; to remove one program's class, delete HKLM\SOFTWARE\Classes\` + path + ` or HKCU\Software\Classes\` + path
		}
		return fmt.Errorf("deleting %s is refused: it is a hive or a key straight under one%s", hive+`\`+path, hint)
	}

	if hiveFile != "" {
		// Loaded in checkOnly too, as reading the keys needs it; the deferred unload runs after s.Close below
		// and sets the named result err, so a failed unload fails the step.
		unload, lerr := loadHive(hiveFile, hiveMount)
		if lerr != nil {
			return lerr
		}
		task.Log("Loaded the hive file %s at HKLM\\%s", hiveFile, hiveMount)
		defer func() {
			if uerr := unload(); uerr != nil && err == nil {
				err = fmt.Errorf("unload the hive file %s from HKLM\\%s: %w", hiveFile, hiveMount, uerr)
			}
		}()
	}
	s, err := open(hive, view, r.CheckOnly)
	if err != nil {
		return err
	}
	defer s.Close()
	key := strings.TrimSuffix(hive+`\`+path, `\`)
	exists, err := s.KeyExists(path)
	if err != nil {
		return err
	}
	label := fmt.Sprintf("value %q of %s", name, key)

	if state == "absent" && !deleteKey {
		name, valueName, label = "(Default)", "", fmt.Sprintf("value %q of %s", "(Default)", key)
	}
	if state == "absent" {
		if name != "" {
			if !exists {
				task.Log("The key %s does not exist", key)
				return nil
			}
			_, found, err := s.Get(path, valueName)
			if err != nil {
				return err
			}
			if !found {
				task.Log("The value %q of %s does not exist", name, key)
				return nil
			}
			return r.Change("delete the "+label, func() error { return s.DeleteValue(path, valueName) })
		}
		if !exists {
			task.Log("The key %s does not exist", key)
			return nil
		}
		sub, err := s.HasSubkeys(path)
		if err != nil {
			return err
		}
		if sub && !recursive {
			return fmt.Errorf("the key %s has subkeys: set deleteKeyRecursive to true to delete them too", key)
		}
		return r.Change("delete the key "+key, func() error { return s.DeleteKey(path, recursive) })
	}

	if !exists {
		if err := r.Change("create the key "+key, func() error { return s.CreateKey(path) }); err != nil {
			return err
		}
	} else {
		task.Log("The key %s exists", key)
	}
	if name == "" {
		return nil
	}
	if exists {
		cur, found, err := s.Get(path, valueName)
		if err != nil {
			return err
		}
		if found && cur == want {
			task.Log("The %s is already %s %q", label, want.Type, want.Data)
			return nil
		}
		if found {
			task.Log("The %s is %s %q", label, cur.Type, cur.Data)
		}
	}
	return r.Change(fmt.Sprintf("set the %s to %s %q", label, want.Type, want.Data), func() error { return s.Set(path, valueName, want) })
}
