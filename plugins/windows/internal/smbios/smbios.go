// SPDX-License-Identifier: Apache-2.0

// Package smbios reads the firmware's SMBIOS strings, for WinFacts and WinProductFacts.
package smbios

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// smbiosFields are the strings read from the firmware's SMBIOS structures: by type, the offset of the
// string number in the structure, and the name in the result.
var smbiosFields = []struct {
	typ, off byte
	name     string
}{
	{0, 4, "biosVendor"}, {0, 5, "biosVersion"}, {0, 8, "biosDate"},
	{1, 4, "systemManufacturer"}, {1, 5, "systemProduct"}, {1, 6, "systemVersion"}, {1, 7, "systemSerial"},
	{1, 0x19, "systemSku"}, {1, 0x1A, "systemFamily"},
	{2, 4, "boardManufacturer"}, {2, 5, "boardProduct"}, {2, 6, "boardVersion"}, {2, 7, "boardSerial"},
}

// Parse reads the raw SMBIOS data GetSystemFirmwareTable('RSMB') gives: an 8-byte header with the table
// length, then structures of a type, a length, a handle, the formatted part and a set of strings ended
// by two NULs. Only the first structure of each type counts. Bad data ends the reading, keeping what was read.
func Parse(raw []byte) map[string]string {
	out := map[string]string{}
	if len(raw) < 8 {
		return out
	}
	b := raw[8:]
	if n := int(binary.LittleEndian.Uint32(raw[4:])); n < len(b) {
		b = b[:n]
	}
	seen := map[byte]bool{}
	for len(b) >= 4 {
		typ, size := b[0], int(b[1])
		if typ == 127 || size < 4 || size > len(b) {
			break // the end-of-table structure, or bad data
		}
		end := strings.Index(string(b[size:]), "\x00\x00")
		if end < 0 {
			break
		}
		formatted, strs := b[:size], strings.Split(string(b[size:size+end]), "\x00")
		if !seen[typ] {
			seen[typ] = true
			for _, f := range smbiosFields {
				if f.typ != typ || int(f.off) >= size {
					continue
				}
				if i := int(formatted[f.off]); i > 0 && i <= len(strs) {
					if s := strings.TrimSpace(strs[i-1]); s != "" {
						out[f.name] = s
					}
				}
			}
			if typ == 1 && size >= 0x18 {
				if u := uuid(formatted[8:0x18]); u != "" {
					out["systemUuid"] = u
				}
			}
		}
		b = b[size+end+2:]
	}
	return out
}

// uuid formats a system UUID as SMBIOS 2.6 and later store it: the first three fields little-endian.
// All zero or all 0xFF bytes mean no UUID is set.
func uuid(u []byte) string {
	if strings.Trim(string(u), "\x00") == "" || strings.Trim(string(u), "\xff") == "" {
		return ""
	}
	return fmt.Sprintf("%08X-%04X-%04X-%X-%X", binary.LittleEndian.Uint32(u), binary.LittleEndian.Uint16(u[4:]),
		binary.LittleEndian.Uint16(u[6:]), u[8:10], u[10:16])
}
