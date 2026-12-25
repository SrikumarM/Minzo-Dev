// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode/utf16"

	"minzo.dev/plugins/internal/task"
)

// fake is a registry of keys by "HIVE\path"; it records every read.
type fake struct {
	keys  map[string]*key
	err   error
	calls []string
}

func (f *fake) ReadKey(hive, path string) (*key, error) {
	f.calls = append(f.calls, hive+`\`+path)
	if f.err != nil {
		return nil, f.err
	}
	return f.keys[hive+`\`+path], nil
}

func sz(s string) []byte {
	var b []byte
	for _, c := range append(utf16.Encode([]rune(s)), 0) {
		b = append(b, byte(c), byte(c>>8))
	}
	return b
}

func newFake() *fake {
	return &fake{keys: map[string]*key{
		`HKLM\SOFTWARE\Minzo`: {Subkeys: []string{"Sub1", "Sub2"}, Values: []value{
			{"", 1, sz("default data")},
			{"Name", 1, sz("minzo")},
			{"Path", 2, sz(`%ProgramFiles%\Minzo`)},
			{"List", 7, append(append(sz("a"), sz("b")...), 0, 0)},
			{"Count", 4, []byte{42, 0, 0, 0}},
			{"Big", 11, []byte{1, 0, 0, 0, 1, 0, 0, 0}},
			{"Blob", 3, []byte{0xde, 0xad}},
			{"Huge", 3, bytes.Repeat([]byte{1}, maxScalar)},
		}},
		`HKLM\SOFTWARE\Empty`: {},
		`HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon`: {Values: []value{
			{"DefaultUserName", 1, sz("admin")},
			{"DefaultPassword", 1, sz("hunter2")},
			{"PasswordExpiryWarning", 4, []byte{5, 0, 0, 0}},
			{"DigitalProductId", 3, []byte("BCDFG-HJKMP")},
		}},
		`HKLM\SAM\SAM`: {Values: []value{{"C", 3, []byte("hash-hunter2")}}},
		`HKCU\`:        {Subkeys: []string{"Software"}},
	}}
}

var unescape = strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")

// capture runs WinRegStat with the inputs and returns its error, outputs and plain log lines.
func capture(t *testing.T, f *fake, in map[string]string) (error, map[string]string, string) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	for _, k := range []string{"path", "name"} {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = os.Stdout }()
	err := run(f)
	outs, logs := map[string]string{}, ""
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[k] = unescape.Replace(v)
		} else if line != "" {
			logs += line + "\n"
		}
	}
	return err, outs, logs
}

func result(t *testing.T, outs map[string]string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(outs["resultFile"])
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestValues(t *testing.T) {
	for _, tc := range []struct{ name, typ, value string }{
		{"Name", "REG_SZ", "minzo"},
		{"name", "REG_SZ", "minzo"}, // value names have no case
		{"(Default)", "REG_SZ", "default data"},
		{"(default)", "REG_SZ", "default data"},
		{"Path", "REG_EXPAND_SZ", `%ProgramFiles%\Minzo`},
		{"List", "REG_MULTI_SZ", "a\nb"},
		{"Count", "REG_DWORD", "42"},
		{"Big", "REG_QWORD", "4294967297"},
		{"Blob", "REG_BINARY", "dead"},
	} {
		err, outs, _ := capture(t, newFake(), map[string]string{"path": `HKLM:\SOFTWARE\Minzo`, "name": tc.name})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if outs["exists"] != "true" || outs["type"] != tc.typ || outs["value"] != tc.value {
			t.Errorf("%s: outputs %v", tc.name, outs)
		}
	}
}

func TestHugeValueOnlyInJSON(t *testing.T) {
	err, outs, logs := capture(t, newFake(), map[string]string{"path": `HKLM\SOFTWARE\Minzo`, "name": "Huge"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := outs["value"]; ok || !strings.Contains(logs, "only in json") {
		t.Fatalf("a %d byte value went to the value output: %v", 2*maxScalar, logs)
	}
	if v := result(t, outs)["value"].(string); len(v) != 2*maxScalar {
		t.Fatalf("the result holds %d hex digits", len(v))
	}
}

func TestKey(t *testing.T) {
	err, outs, _ := capture(t, newFake(), map[string]string{"path": `HKEY_LOCAL_MACHINE\SOFTWARE\Minzo\`})
	if err != nil {
		t.Fatal(err)
	}
	if outs["exists"] != "true" || outs["type"] != "" {
		t.Fatalf("outputs %v", outs)
	}
	m := result(t, outs)
	props := m["properties"].(map[string]any)
	if len(props) != 8 || m["path"] != `HKLM\SOFTWARE\Minzo` {
		t.Fatalf("result %v", m)
	}
	if c := props["Count"].(map[string]any); c["type"] != "REG_DWORD" || c["value"] != 42.0 {
		t.Fatalf("Count is %v", c)
	}
	if l := props["List"].(map[string]any)["value"].([]any); len(l) != 2 || l[1] != "b" {
		t.Fatalf("List is %v", l)
	}
	if props["(Default)"] == nil || len(m["subKeys"].([]any)) != 2 {
		t.Fatalf("result %v", m)
	}
}

func TestEmptyKeyAndHiveRoot(t *testing.T) {
	err, outs, _ := capture(t, newFake(), map[string]string{"path": `HKLM:\SOFTWARE\Empty`})
	if m := result(t, outs); err != nil || m["subKeys"] == nil || m["properties"] == nil {
		t.Fatalf("err %v, result %v: an empty key needs empty lists, not null", err, m)
	}
	f := newFake()
	err, outs, _ = capture(t, f, map[string]string{"path": `HKCU:`})
	if err != nil || outs["exists"] != "true" || f.calls[0] != `HKCU\` {
		t.Fatalf("hive root: %v %v %q", err, outs, f.calls)
	}
}

func TestMissing(t *testing.T) {
	for _, in := range []map[string]string{
		{"path": `HKLM:\SOFTWARE\Gone`},
		{"path": `HKLM:\SOFTWARE\Gone`, "name": "x"},
		{"path": `HKLM:\SOFTWARE\Minzo`, "name": "NoSuchValue"},
	} {
		err, outs, _ := capture(t, newFake(), in)
		if err != nil || outs["exists"] != "false" || outs["changed"] != "" || outs["type"] != "" {
			t.Errorf("%v: err %v, outputs %v", in, err, outs)
		}
		if result(t, outs)["exists"] != false {
			t.Errorf("%v: the result says it exists", in)
		}
	}
}

func TestReadError(t *testing.T) {
	f := newFake()
	f.err = errors.New("Access is denied.")
	err, outs, _ := capture(t, f, map[string]string{"path": `HKLM:\SAM\SAM`})
	if err == nil || !strings.Contains(err.Error(), `HKLM\SAM\SAM`) || len(outs) != 0 {
		t.Fatalf("err %v, outputs %v", err, outs)
	}
}

func TestDecodeOdd(t *testing.T) {
	for _, tc := range []struct {
		v    value
		want string
	}{
		{value{Type: 4, Data: []byte{1, 2}}, "0102"},              // a DWORD of the wrong size is shown as hex
		{value{Type: 1, Data: []byte{'a', 0, 'b'}}, "a"},          // an odd last byte is dropped
		{value{Type: 1, Data: []byte{'a', 0, 0, 0, 'b', 0}}, "a"}, // the string ends at its first NUL
		{value{Type: 7, Data: nil}, ""},                           // an empty list
		{value{Type: 5, Data: []byte{0, 0, 1, 0}}, "256"},         // big-endian
		{value{Type: 99, Data: []byte{7}}, "07"},                  // an unknown type
		{value{Type: 7, Data: append(sz("x"), 'y', 0)}, "x\ny"},   // a list without its last empty string
	} {
		if _, got := decode(tc.v); got != tc.want {
			t.Errorf("decode(%v) = %q, want %q", tc.v, got, tc.want)
		}
	}
	if typeName(99) != "0x63" {
		t.Error(typeName(99))
	}
}

// TestSecretsHidden: a password value, a product id and anything under SAM or SECURITY reach no output,
// whether listed with the key or asked for by name; their type and the other values still do.
func TestSecretsHidden(t *testing.T) {
	const winlogon = `HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon`
	for _, in := range []map[string]string{
		{"path": winlogon},
		{"path": winlogon, "name": "defaultpassword"},
		{"path": winlogon, "name": "DigitalProductId"},
		{"path": `HKLM:\SAM\SAM`},
		{"path": `hklm:\SAM\SAM`, "name": "c"},
	} {
		err, outs, logs := capture(t, newFake(), in)
		b, _ := os.ReadFile(outs["resultFile"])
		all := fmt.Sprint(outs) + logs + string(b)
		if err != nil || outs["exists"] != "true" {
			t.Fatalf("%v: err %v, outputs %v", in, err, outs)
		}
		for _, secret := range []string{"hunter2", "BCDFG", hex.EncodeToString([]byte("BCDFG")), hex.EncodeToString([]byte("hash"))} {
			if strings.Contains(all, secret) {
				t.Errorf("%v: %q reached the outputs or the log: %s", in, secret, all)
			}
		}
		if _, ok := outs["value"]; ok || in["name"] != "" && (outs["type"] == "" || result(t, outs)["hidden"] != true) {
			t.Errorf("%v: outputs %v, result %s", in, outs, b)
		}
	}
	_, outs, _ := capture(t, newFake(), map[string]string{"path": winlogon})
	props := result(t, outs)["properties"].(map[string]any)
	if props["DefaultUserName"].(map[string]any)["value"] != "admin" || props["PasswordExpiryWarning"].(map[string]any)["value"] != 5.0 ||
		props["DefaultPassword"].(map[string]any)["type"] != "REG_SZ" {
		t.Fatalf("properties %v", props)
	}
	if !hidden("HKLM", `security\Policy\Secrets`, value{Name: "CurrVal", Type: 3}) || hidden("HKCU", `SAM`, value{Name: "x", Type: 1}) ||
		hidden("HKLM", `SOFTWARE\SAMple`, value{Name: "x", Type: 1}) {
		t.Fatal("hidden picks the wrong keys")
	}
}
