// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// value is one registry value as the registry gives it: its type number and raw data bytes.
type value struct {
	Name string // "" is the key's default value
	Type uint32
	Data []byte
}

// key is what one registry key holds.
type key struct {
	Subkeys []string
	Values  []value
}

// reader is the one read WinRegStat makes.
type reader interface {
	// ReadKey reads the key at path ("" for the hive root) in hive, in the 64-bit view; nil and no error when it is missing.
	ReadKey(hive, path string) (*key, error)
}

var hiveNames = map[string]string{"HKLM": "HKLM", "HKEY_LOCAL_MACHINE": "HKLM", "HKCU": "HKCU", "HKEY_CURRENT_USER": "HKCU",
	"HKCR": "HKCR", "HKEY_CLASSES_ROOT": "HKCR", "HKU": "HKU", "HKEY_USERS": "HKU", "HKCC": "HKCC", "HKEY_CURRENT_CONFIG": "HKCC"}

// defaultName is how the input name and the result name the unnamed default value.
const defaultName = "(Default)"

// maxScalar is the longest value output; a longer value is only in json and resultFile.
const maxScalar = 4096

// parsePath splits HKLM:\SOFTWARE\App, HKLM\SOFTWARE\App or HKEY_LOCAL_MACHINE\SOFTWARE\App into its hive and key path.
func parsePath(p string) (hive, path string, err error) {
	bad := func(why string) error { return fmt.Errorf("the input path is %q; %s", p, why) }
	if err := check.Line("path", p); err != nil {
		return "", "", err
	}
	root, rest, _ := strings.Cut(p, `\`)
	if hive = hiveNames[strings.ToUpper(strings.TrimSuffix(root, ":"))]; hive == "" {
		return "", "", bad("it must start with HKLM, HKCU, HKCR, HKU or HKCC, such as HKLM:\\SOFTWARE\\App")
	}
	path = strings.TrimRight(rest, `\`)
	if path == "" {
		return hive, "", nil
	}
	for _, k := range strings.Split(path, `\`) {
		switch {
		case k == "":
			return "", "", bad("it has an empty key name")
		case k == "." || k == "..":
			return "", "", bad("it holds a . or .. key name; the registry has no relative paths")
		case len(k) > 255:
			return "", "", bad("a key name in it is longer than 255 characters")
		}
	}
	return hive, path, nil
}

type inputs struct {
	hive, path, name string
	hasName          bool
}

func readInputs() (inputs, error) {
	var in inputs
	p, err := task.Required("path")
	if err != nil {
		return in, err
	}
	if in.hive, in.path, err = parsePath(p); err != nil {
		return in, err
	}
	in.name = task.Input("name")
	if err := check.Line("name", in.name); err != nil {
		return in, err
	}
	if len(in.name) > 16383 {
		return in, fmt.Errorf("the input name is longer than the 16383 characters a value name can have")
	}
	in.hasName = in.name != ""
	if strings.EqualFold(in.name, defaultName) {
		in.name = ""
	}
	return in, nil
}

var typeNames = map[uint32]string{0: "REG_NONE", 1: "REG_SZ", 2: "REG_EXPAND_SZ", 3: "REG_BINARY", 4: "REG_DWORD",
	5: "REG_DWORD_BIG_ENDIAN", 6: "REG_LINK", 7: "REG_MULTI_SZ", 8: "REG_RESOURCE_LIST", 9: "REG_FULL_RESOURCE_DESCRIPTOR",
	10: "REG_RESOURCE_REQUIREMENTS_LIST", 11: "REG_QWORD"}

func typeName(t uint32) string {
	if n, ok := typeNames[t]; ok {
		return n
	}
	return fmt.Sprintf("0x%X", t)
}

// utf16String decodes UTF-16LE data up to its first NUL; an odd last byte is dropped.
func utf16String(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	for i, c := range u {
		if c == 0 {
			u = u[:i]
			break
		}
	}
	return string(utf16.Decode(u))
}

// utf16Strings decodes REG_MULTI_SZ data: strings ended by NUL, the list ended by an empty one.
func utf16Strings(b []byte) []string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	out := []string{}
	start := 0
	for i := 0; i <= len(u); i++ {
		if i == len(u) || u[i] == 0 {
			if i == start {
				break
			}
			out = append(out, string(utf16.Decode(u[start:i])))
			start = i + 1
		}
	}
	return out
}

// decode gives the data of v as JSON shows it, and as the value output does.
func decode(v value) (any, string) {
	switch {
	case v.Type == 1 || v.Type == 2 || v.Type == 6:
		s := utf16String(v.Data)
		return s, s
	case v.Type == 7:
		l := utf16Strings(v.Data)
		return l, strings.Join(l, "\n")
	case v.Type == 4 && len(v.Data) == 4:
		n := binary.LittleEndian.Uint32(v.Data)
		return n, strconv.FormatUint(uint64(n), 10)
	case v.Type == 5 && len(v.Data) == 4:
		n := binary.BigEndian.Uint32(v.Data)
		return n, strconv.FormatUint(uint64(n), 10)
	case v.Type == 11 && len(v.Data) == 8:
		n := binary.LittleEndian.Uint64(v.Data)
		return n, strconv.FormatUint(n, 10)
	}
	// Binary data, and a number of the wrong size, as lower-case hex.
	s := hex.EncodeToString(v.Data)
	return s, s
}

// describe is the JSON form of one value; a hidden one gives its type only.
func describe(hive, path string, v value) map[string]any {
	if hidden(hive, path, v) {
		return map[string]any{"type": typeName(v.Type), "hidden": true}
	}
	d, _ := decode(v)
	return map[string]any{"type": typeName(v.Type), "value": d}
}

// hidden says v may hold a secret that must not reach the outputs, which the server keeps in plain text:
// every value under HKLM\SAM and HKLM\SECURITY (password hashes, LSA secrets), a text or binary value
// whose name holds "password" (such as Winlogon's DefaultPassword), and DigitalProductId*, from which the
// full product key can be read back.
func hidden(hive, path string, v value) bool {
	first, _, _ := strings.Cut(path, `\`)
	if hive == "HKLM" && (strings.EqualFold(first, "SAM") || strings.EqualFold(first, "SECURITY")) {
		return true
	}
	n := strings.ToLower(v.Name)
	return strings.HasPrefix(n, "digitalproductid") || strings.Contains(n, "password") && v.Type != 4 && v.Type != 5 && v.Type != 11
}

func displayName(n string) string {
	if n == "" {
		return defaultName
	}
	return n
}

func run(r reader) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	full := strings.TrimSuffix(in.hive+`\`+in.path, `\`)
	k, err := r.ReadKey(in.hive, in.path)
	if err != nil {
		return fmt.Errorf("read the key %s: %w", full, err)
	}
	result := map[string]any{"path": full, "exists": k != nil}
	outs := map[string]string{"exists": strconv.FormatBool(k != nil)}
	switch {
	case k == nil:
		task.Log("The key %s does not exist", full)
	case in.hasName:
		result["name"] = displayName(in.name)
		var found *value
		for i := range k.Values {
			if strings.EqualFold(k.Values[i].Name, in.name) {
				found = &k.Values[i]
				break
			}
		}
		if found == nil {
			result["exists"], outs["exists"] = false, "false"
			task.Log("The key %s has no value %s", full, displayName(in.name))
			break
		}
		result["type"], outs["type"] = typeName(found.Type), typeName(found.Type)
		d, s := decode(*found)
		switch {
		case hidden(in.hive, in.path, *found):
			result["hidden"] = true
			task.Log("The value %s of %s may hold a secret, so its data is left out of the outputs", displayName(found.Name), full)
		case len(s) <= maxScalar:
			result["value"], outs["value"] = d, s
		default:
			result["value"] = d
			task.Log("The value is %d bytes, over the %d of the value output, so it is only in json and resultFile", len(s), maxScalar)
		}
		task.Log("The value %s of %s is %s", displayName(found.Name), full, typeName(found.Type))
	default:
		props := map[string]any{}
		for _, v := range k.Values {
			props[displayName(v.Name)] = describe(in.hive, in.path, v)
		}
		subkeys := k.Subkeys
		if subkeys == nil {
			subkeys = []string{}
		}
		result["properties"], result["subKeys"] = props, subkeys
		task.Log("The key %s has %d subkeys and %d values", full, len(k.Subkeys), len(k.Values))
	}
	return infoout.Write("WinRegStat", result, outs)
}
