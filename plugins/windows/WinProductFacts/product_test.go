// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/smbios"
)

type fake struct {
	strs   map[string]string
	strErr error
	tables map[string][]byte
	fwErr  error
	lics   []license
	licErr error
}

func (f *fake) String(path, name string) (string, bool, error) {
	if f.strErr != nil {
		return "", false, f.strErr
	}
	v, ok := f.strs[name]
	return v, ok, nil
}

func (f *fake) Firmware(provider, table string) ([]byte, error) {
	if f.fwErr != nil {
		return nil, f.fwErr
	}
	return f.tables[provider+table], nil
}

func (f *fake) Licenses() ([]license, error) { return f.lics, f.licErr }

const testKey = "ABCDE-FGHIJ-KLMNO-PQRST-UVWXY"

func msdm(key string) []byte {
	t := make([]byte, 56)
	copy(t, "MSDM")
	binary.LittleEndian.PutUint32(t[52:], uint32(len(key)))
	return append(t, key...)
}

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

func sampleSMBIOS() []byte {
	bios := structure(0, []byte{1, 2, 0, 0, 3, 0}, "Minzo BIOS Inc.", "1.2.3", "12/01/2026")
	sys := make([]byte, 0x1B-4)
	sys[0], sys[1], sys[2], sys[3] = 1, 2, 0, 3 // manufacturer, product, no version, serial
	copy(sys[4:20], []byte{0x33, 0x22, 0x11, 0x00, 0x55, 0x44, 0x77, 0x66, 0x88, 0x99, 0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF})
	sys[0x19-4], sys[0x1A-4] = 0, 4
	system := structure(1, sys, "Minzo Machines", "Model 9", "SN-0042 ", "Family X")
	board := structure(2, []byte{0, 0, 0, 0})                      // no strings at all
	again := structure(1, sys, "Other", "Other", "Other", "Other") // a second system structure is ignored
	return rawSMBIOS(bios, system, board, again, structure(127, nil))
}

func newFake() *fake {
	return &fake{
		strs:   map[string]string{"ProductId": "00330-80000-00000-AA123", "ProductName": "Windows 10 Pro", "EditionID": "Professional", "CurrentBuild": "26300"},
		tables: map[string][]byte{"ACPIMSDM": msdm(testKey), "RSMB": sampleSMBIOS()},
		lics: []license{
			{SKU: "a", Name: "Windows(R), ESU add-on", Channel: "Retail", Status: 0},
			{SKU: "b", Name: "Windows(R), Professional edition", Description: "Windows(R) Operating System, RETAIL channel", Channel: "Retail", PartialKey: "UVWXY", Status: 1},
		},
	}
}

func capture(t *testing.T, f *fake) (error, map[string]string, string, map[string]any) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = os.Stdout }()
	err := run(f)
	outs := map[string]string{}
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[k] = v
		}
	}
	var res map[string]any
	if b, rerr := os.ReadFile(outs["resultFile"]); rerr == nil {
		json.Unmarshal(b, &res)
	}
	return err, outs, out.String(), res
}

func TestProduct(t *testing.T) {
	err, outs, log, res := capture(t, newFake())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"productId": "00330-80000-00000-AA123", "firmwareKeyPresent": "true", "licenseEdition": "Windows(R), Professional edition",
		"licenseChannel": "Retail", "licenseStatus": "Licensed"}
	for k, v := range want {
		if outs[k] != v {
			t.Errorf("output %s = %q, want %q", k, outs[k], v)
		}
	}
	// The full key reaches no output, no result and no log line.
	if strings.Contains(log, "FGHIJ") || res["firmwareKeyPresent"] != true {
		t.Errorf("the product key leaked or is not reported present: %q", log)
	}
	bios := res["bios"].(map[string]any)
	for k, v := range map[string]string{"biosVendor": "Minzo BIOS Inc.", "biosVersion": "1.2.3", "biosDate": "12/01/2026",
		"systemManufacturer": "Minzo Machines", "systemProduct": "Model 9", "systemSerial": "SN-0042", "systemFamily": "Family X",
		"systemUuid": "00112233-4455-6677-8899-AABBCCDDEEFF"} {
		if bios[k] != v {
			t.Errorf("bios %s = %v, want %q", k, bios[k], v)
		}
	}
	if _, ok := bios["systemVersion"]; ok || len(res["licenses"].([]any)) != 2 || res["editionID"] != "Professional" {
		t.Errorf("result %v", res)
	}
}

func TestNothingReadable(t *testing.T) {
	f := newFake()
	f.strErr, f.fwErr, f.licErr, f.lics = errors.New("denied"), errors.New("denied"), errors.New("0xC004F012"), nil
	err, outs, log, res := capture(t, f)
	if err != nil {
		t.Fatal(err)
	}
	if outs["productId"] != "" || outs["licenseStatus"] != "" || strings.Count(log, "type=warning") != 4 {
		t.Fatalf("outputs %v, log %q", outs, log)
	}
	if l := res["licenses"].([]any); len(l) != 0 {
		t.Fatalf("licenses %v", l)
	}
}

func TestNoFirmwareKeyAndUnlicensed(t *testing.T) {
	f := newFake()
	delete(f.tables, "ACPIMSDM")
	f.lics = []license{{SKU: "x", Name: "Windows(R), ServerStandard edition", Channel: "Volume:GVLK", Status: 2, GraceMinutes: 43200}}
	_, outs, log, _ := capture(t, f)
	if outs["firmwareKeyPresent"] != "false" || outs["licenseStatus"] != "InGracePeriod" || strings.Contains(log, "setsecret") {
		t.Fatalf("outputs %v", outs)
	}
}

func TestFirmwareKey(t *testing.T) {
	for _, tc := range []struct {
		t    []byte
		want string
	}{
		{msdm(testKey), testKey},
		{msdm(testKey + "\x00\x00"), testKey},
		{msdm(""), ""},
		{msdm("abc;$(x)"), ""}, // not a key
		{msdm(testKey)[:40], ""},
		{nil, ""},
	} {
		if got := firmwareKey(tc.t); got != tc.want {
			t.Errorf("firmwareKey = %q, want %q", got, tc.want)
		}
	}
	bad := msdm(testKey)
	binary.LittleEndian.PutUint32(bad[52:], 1<<30) // a wrong length reads the 29 characters of a key
	if got := firmwareKey(bad); got != testKey {
		t.Errorf("a huge length: %q", got)
	}
}

func FuzzSMBIOS(f *testing.F) {
	f.Add(sampleSMBIOS())
	f.Add(msdm(testKey))
	f.Fuzz(func(t *testing.T, b []byte) {
		smbios.Parse(b)
		firmwareKey(b)
	})
}
