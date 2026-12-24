// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"io"
	"os"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// TestRealRegistry writes the real registry, under HKCU\Software\MinzoPluginTests only, and deletes
// that key afterwards. It runs only with MINZO_REGISTRY_TESTS=1.
func TestRealRegistry(t *testing.T) {
	if os.Getenv("MINZO_REGISTRY_TESTS") != "1" {
		t.Skip("set MINZO_REGISTRY_TESTS=1 to write HKCU\\Software\\MinzoPluginTests")
	}
	task.Out = io.Discard
	const base = `Software\MinzoPluginTests`
	cleanup := func() {
		s, _ := open("HKCU", "64", false)
		if ok, _ := s.KeyExists(base); ok {
			if err := s.DeleteKey(base, true); err != nil {
				t.Error(err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	steps := []struct {
		name   string
		inputs map[string]string
		want   *value // read back from HKCU\Software\MinzoPluginTests\Reg after the step, value "V"
	}{
		{"key", map[string]string{"PATH": `HKCU:\` + base + `\Reg\Sub`}, nil},
		{"string", map[string]string{"NAME": "V", "DATA": "hello "}, &value{"string", "hello "}},
		{"expandstring", map[string]string{"NAME": "V", "TYPE": "expandstring", "DATA": `%TEMP%\x`}, &value{"expandstring", `%TEMP%\x`}},
		{"multistring", map[string]string{"NAME": "V", "TYPE": "multistring", "DATA": "a\nb, c"}, &value{"multistring", "a\nb, c"}},
		{"empty multistring", map[string]string{"NAME": "V", "TYPE": "multistring", "DATA": ""}, &value{"multistring", ""}},
		{"dword", map[string]string{"NAME": "V", "TYPE": "dword", "DATA": "0xffffffff"}, &value{"dword", "4294967295"}},
		{"qword", map[string]string{"NAME": "V", "TYPE": "qword", "DATA": "18446744073709551615"}, &value{"qword", "18446744073709551615"}},
		{"binary", map[string]string{"NAME": "V", "TYPE": "binary", "DATA": "00 01 fe ff"}, &value{"binary", "0001feff"}},
		{"default value", map[string]string{"NAME": "(Default)", "DATA": "d"}, nil},
		{"delete the value", map[string]string{"NAME": "V", "STATE": "absent"}, nil},
		{"delete the key", map[string]string{"STATE": "absent", "DELETEKEYRECURSIVE": "true"}, nil},
	}
	for _, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			t.Setenv("INPUT_PATH", `HKEY_CURRENT_USER\`+base+`\Reg`)
			for k, v := range st.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			for i, wantChanged := range []bool{true, false} {
				r := &task.Run{}
				if err := run(r, open); err != nil {
					t.Fatal(err)
				}
				if r.Changed != wantChanged {
					t.Errorf("run %d changed %v, want %v", i+1, r.Changed, wantChanged)
				}
			}
			if st.want != nil {
				s, _ := open("HKCU", "64", true)
				got, found, err := s.Get(base+`\Reg`, "V")
				if err != nil || !found || got != *st.want {
					t.Errorf("read back %+v found %v err %v, want %+v", got, found, err, *st.want)
				}
			}
		})
	}
}
