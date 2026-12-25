// SPDX-License-Identifier: Apache-2.0

package smbios

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// rawSMBIOS builds the RSMB data: the 8-byte header, then each structure with its strings.
func rawSMBIOS(structs ...[]byte) []byte {
	var body []byte
	for _, s := range structs {
		body = append(body, s...)
	}
	h := make([]byte, 8)
	binary.LittleEndian.PutUint32(h[4:], uint32(len(body)))
	return append(h, body...)
}

func structure(typ byte, formatted []byte, strs ...string) []byte {
	b := append([]byte{typ, byte(4 + len(formatted)), 0, 0}, formatted...)
	if len(strs) == 0 {
		return append(b, 0, 0)
	}
	for _, s := range strs {
		b = append(append(b, s...), 0)
	}
	return append(b, 0)
}

func TestSMBIOSBadData(t *testing.T) {
	for _, b := range [][]byte{nil, make([]byte, 8), rawSMBIOS([]byte{1, 200, 0, 0}), rawSMBIOS([]byte{1, 2, 0, 0}),
		rawSMBIOS(structure(0, []byte{9, 9, 9, 9, 9})[:9])} {
		if got := Parse(b); len(got) != 0 {
			t.Errorf("Parse(%v) = %v", b, got)
		}
	}
	if uuid(bytes.Repeat([]byte{0xff}, 16)) != "" || uuid(make([]byte, 16)) != "" {
		t.Error("an unset UUID")
	}
}
