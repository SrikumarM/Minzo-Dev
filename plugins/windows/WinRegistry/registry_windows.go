// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var hives = map[string]registry.Key{"HKLM": registry.LOCAL_MACHINE, "HKCU": registry.CURRENT_USER,
	"HKCR": registry.CLASSES_ROOT, "HKU": registry.USERS}

var typeNames = map[uint32]string{registry.SZ: "string", registry.EXPAND_SZ: "expandstring", registry.MULTI_SZ: "multistring",
	registry.DWORD: "dword", registry.QWORD: "qword", registry.BINARY: "binary"}

// RegDeleteKeyExW takes the view; registry.DeleteKey does not, so it would miss a 32-bit key.
var regDeleteKeyEx = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegDeleteKeyExW")

type winStore struct {
	root     registry.Key
	hive     string
	view     uint32
	readOnly bool
}

func open(hive, view string, readOnly bool) (store, error) {
	v := uint32(registry.WOW64_64KEY)
	if view == "32" {
		v = registry.WOW64_32KEY
	}
	return &winStore{root: hives[hive], hive: hive, view: v, readOnly: readOnly}, nil
}

func (w *winStore) Close() {}

func (w *winStore) name(path string) string { return strings.TrimSuffix(w.hive+`\`+path, `\`) }

// fail names the key and, on access denied, says what rights a change needs.
func (w *winStore) fail(what, path string, err error) error {
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return fmt.Errorf("%s %s: %w (a change here needs an agent running as administrator)", what, w.name(path), err)
	}
	return fmt.Errorf("%s %s: %w", what, w.name(path), err)
}

func (w *winStore) openKey(path string, access uint32) (registry.Key, error) {
	return registry.OpenKey(w.root, path, access|w.view)
}

func (w *winStore) KeyExists(path string) (bool, error) {
	k, err := w.openKey(path, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, w.fail("open", path, err)
	}
	k.Close()
	return true, nil
}

func (w *winStore) HasSubkeys(path string) (bool, error) {
	k, err := w.openKey(path, registry.QUERY_VALUE)
	if err != nil {
		return false, w.fail("open", path, err)
	}
	defer k.Close()
	st, err := k.Stat()
	if err != nil {
		return false, w.fail("read", path, err)
	}
	return st.SubKeyCount > 0, nil
}

func (w *winStore) Get(path, name string) (value, bool, error) {
	k, err := w.openKey(path, registry.QUERY_VALUE)
	if err != nil {
		return value{}, false, w.fail("open", path, err)
	}
	defer k.Close()
	_, typ, err := k.GetValue(name, nil)
	if errors.Is(err, registry.ErrNotExist) {
		return value{}, false, nil
	}
	if err != nil {
		return value{}, false, w.fail("read the value "+strconv.Quote(name)+" of", path, err)
	}
	v := value{Type: typeNames[typ]}
	switch typ {
	case registry.SZ, registry.EXPAND_SZ:
		v.Data, _, err = k.GetStringValue(name)
	case registry.MULTI_SZ:
		var items []string
		items, _, err = k.GetStringsValue(name)
		v.Data = strings.Join(items, "\n")
	case registry.DWORD, registry.QWORD:
		var n uint64
		n, _, err = k.GetIntegerValue(name)
		v.Data = strconv.FormatUint(n, 10)
	case registry.BINARY:
		var b []byte
		b, _, err = k.GetBinaryValue(name)
		v.Data = hex.EncodeToString(b)
	default:
		v.Type = "type " + strconv.FormatUint(uint64(typ), 10)
	}
	if err != nil {
		return value{}, false, w.fail("read the value "+strconv.Quote(name)+" of", path, err)
	}
	return v, true, nil
}

func (w *winStore) CreateKey(path string) error {
	k, _, err := registry.CreateKey(w.root, path, registry.CREATE_SUB_KEY|registry.SET_VALUE|w.view)
	if err != nil {
		return w.fail("create", path, err)
	}
	return k.Close()
}

func (w *winStore) Set(path, name string, v value) error {
	k, err := w.openKey(path, registry.SET_VALUE)
	if err != nil {
		return w.fail("open", path, err)
	}
	defer k.Close()
	switch v.Type {
	case "string":
		err = k.SetStringValue(name, v.Data)
	case "expandstring":
		err = k.SetExpandStringValue(name, v.Data)
	case "multistring":
		var items []string
		if v.Data != "" {
			items = strings.Split(v.Data, "\n")
		}
		err = k.SetStringsValue(name, items) // an empty list is written as a single zero character
	case "dword":
		n, _ := strconv.ParseUint(v.Data, 10, 32)
		err = k.SetDWordValue(name, uint32(n))
	case "qword":
		n, _ := strconv.ParseUint(v.Data, 10, 64)
		err = k.SetQWordValue(name, n)
	case "binary":
		b, _ := hex.DecodeString(v.Data)
		err = k.SetBinaryValue(name, b)
	}
	if err != nil {
		return w.fail("set the value "+strconv.Quote(name)+" of", path, err)
	}
	return nil
}

func (w *winStore) DeleteValue(path, name string) error {
	k, err := w.openKey(path, registry.SET_VALUE)
	if err != nil {
		return w.fail("open", path, err)
	}
	defer k.Close()
	if err := k.DeleteValue(name); err != nil {
		return w.fail("delete the value "+strconv.Quote(name)+" of", path, err)
	}
	return nil
}

// DeleteKey deletes the subkeys first when recursive, as a key with subkeys cannot be deleted.
func (w *winStore) DeleteKey(path string, recursive bool) error {
	if recursive {
		k, err := w.openKey(path, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			return w.fail("open", path, err)
		}
		subs, err := k.ReadSubKeyNames(-1)
		k.Close()
		if err != nil {
			return w.fail("list the subkeys of", path, err)
		}
		for _, s := range subs {
			if err := w.DeleteKey(path+`\`+s, true); err != nil {
				return err
			}
		}
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	if rc, _, _ := regDeleteKeyEx.Call(uintptr(w.root), uintptr(unsafe.Pointer(p)), uintptr(w.view), 0); rc != 0 {
		return w.fail("delete", path, windows.Errno(rc))
	}
	return nil
}
