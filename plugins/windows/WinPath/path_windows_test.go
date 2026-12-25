// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"io"
	"os"
	"testing"

	"golang.org/x/sys/windows/registry"
	"minzo.dev/plugins/internal/task"
)

// TestRealRegistry runs the task on HKCU\Software\MinzoWinPathTests in place of the real environment and
// deletes that key afterwards. Nothing is broadcast. It runs only with MINZO_REGISTRY_TESTS=1.
func TestRealRegistry(t *testing.T) {
	if os.Getenv("MINZO_REGISTRY_TESTS") != "1" {
		t.Skip("set MINZO_REGISTRY_TESTS=1 to write HKCU\\Software\\MinzoWinPathTests")
	}
	task.Out = io.Discard
	const path = `Software\MinzoWinPathTests`
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	k.Close()
	t.Cleanup(func() {
		if err := registry.DeleteKey(registry.CURRENT_USER, path); err != nil {
			t.Error(err)
		}
	})
	open := func(string, bool) (envStore, error) { return openKey(registry.CURRENT_USER, path, `HKCU\`+path, false) }
	bc := func() error { return nil }
	for _, st := range []struct {
		name   string
		in     map[string]string
		value  string
		expand bool
	}{
		{"create", map[string]string{"elements": "C:\\minzo-plugin-test\\a\nC:\\minzo-plugin-test\\b"}, `C:\minzo-plugin-test\a;C:\minzo-plugin-test\b`, false},
		{"reference stays unexpanded", map[string]string{"elements": `%TEMP%\mz`}, `C:\minzo-plugin-test\a;C:\minzo-plugin-test\b;%TEMP%\mz`, true},
		{"remove", map[string]string{"elements": `c:\MINZO-PLUGIN-TEST\A\`, "state": "absent"}, `C:\minzo-plugin-test\b;%TEMP%\mz`, true},
	} {
		t.Run(st.name, func(t *testing.T) {
			st.in["name"] = "MZ_TEST_PATH"
			for i, wantChanged := range []bool{true, false} {
				r := &task.Run{}
				if err := run(r, inputs(st.in), open, bc); err != nil {
					t.Fatal(err)
				}
				if r.Changed != wantChanged {
					t.Errorf("run %d changed %v, want %v", i+1, r.Changed, wantChanged)
				}
			}
			s, _ := open("", true)
			v, x, found, err := s.Get("mz_test_path")
			if err != nil || !found || v != st.value || x != st.expand {
				t.Errorf("read back %q expand %v found %v err %v", v, x, found, err)
			}
		})
	}
}
