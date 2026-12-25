// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/smbios"
)

// license is one Windows product SKU with an installed product key, from the Software Licensing API.
type license struct {
	SKU, Name, Description, Channel, PartialKey string
	Status                                      uint32 // SLLICENSINGSTATUS
	GraceMinutes                                uint32
}

// system is every read WinProductFacts makes; none needs administrator rights.
type system interface {
	// String reads a REG_SZ value under HKLM; false when it or its key is missing.
	String(path, name string) (string, bool, error)
	// Firmware reads a firmware table, such as ACPI MSDM or the raw SMBIOS data; nil when there is none.
	Firmware(provider, table string) ([]byte, error)
	Licenses() ([]license, error)
}

var statusNames = map[uint32]string{0: "Unlicensed", 1: "Licensed", 2: "InGracePeriod", 3: "Notification"}

func statusName(s uint32) string {
	if n, ok := statusNames[s]; ok {
		return n
	}
	return strconv.FormatUint(uint64(s), 10)
}

// firmwareKey is the product key the maker stored in the ACPI MSDM table: after the 36-byte ACPI header,
// version, reserved, data type, reserved and data length (4 bytes each), then the key.
func firmwareKey(t []byte) string {
	if len(t) < 56 {
		return ""
	}
	n := int(t[52]) | int(t[53])<<8 | int(t[54])<<16 | int(t[55])<<24
	if n <= 0 || n > len(t)-56 || n > 64 {
		n = min(29, len(t)-56) // a key is 29 characters: five groups of five and the dashes
	}
	k := strings.TrimRight(string(t[56:56+n]), "\x00 ")
	for _, c := range k {
		if !('A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-') {
			return ""
		}
	}
	return k
}

func run(s system) error {
	res := map[string]any{}
	outs := map[string]string{}
	const cv = `SOFTWARE\Microsoft\Windows NT\CurrentVersion`
	if id, ok, err := s.String(cv, "ProductId"); err != nil {
		task.Warning(fmt.Sprintf("The product id is left out: %v", err))
	} else if ok {
		res["productId"], outs["productId"] = id, id
	}
	for _, n := range []string{"ProductName", "EditionID", "DisplayVersion", "CurrentBuild", "InstallationType"} {
		if v, ok, err := s.String(cv, n); err == nil && ok {
			res[strings.ToLower(n[:1])+n[1:]] = v
		}
	}

	// Only whether the firmware holds a key: a full product key never goes into job outputs, which the server
	// keeps in plain text. The licenses' partialProductKey gives its last five characters.
	key := ""
	if t, err := s.Firmware("ACPI", "MSDM"); err != nil {
		task.Warning(fmt.Sprintf("Whether the firmware holds a product key is left out: %v", err))
	} else {
		key = firmwareKey(t)
		res["firmwareKeyPresent"], outs["firmwareKeyPresent"] = key != "", strconv.FormatBool(key != "")
	}

	if raw, err := s.Firmware("RSMB", ""); err != nil {
		task.Warning(fmt.Sprintf("The BIOS facts are left out: %v", err))
	} else {
		res["bios"] = smbios.Parse(raw)
	}

	lics, err := s.Licenses()
	if err != nil {
		task.Warning(fmt.Sprintf("The license facts are left out: %v", err))
	}
	// The edition is the first licensed SKU with a key, else the first with a key: add-ons such as extended
	// updates have keys of their own.
	pick := -1
	list := []any{}
	for i, l := range lics {
		list = append(list, map[string]any{"skuId": l.SKU, "name": l.Name, "description": l.Description, "channel": l.Channel,
			"partialProductKey": l.PartialKey, "status": statusName(l.Status), "graceMinutes": l.GraceMinutes})
		if pick < 0 && l.Status == 1 {
			pick = i
		}
	}
	if pick < 0 && len(lics) > 0 {
		pick = 0
	}
	if pick >= 0 {
		l := lics[pick]
		res["licenseEdition"], res["licenseChannel"], res["licenseStatus"] = l.Name, l.Channel, statusName(l.Status)
		outs["licenseEdition"], outs["licenseChannel"], outs["licenseStatus"] = l.Name, l.Channel, statusName(l.Status)
	}
	res["licenses"] = list
	task.Log("Product id %s, edition %s, license %s, firmware key %v", outs["productId"], outs["licenseEdition"], outs["licenseStatus"], key != "")
	return infoout.Write("WinProductFacts", res, outs)
}
