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

// TestRealRegistry runs the task on a real registry key, HKCU\Software\MinzoPluginTests\Env, in
// place of the real environment, and deletes HKCU\Software\MinzoPluginTests afterwards. Nothing is
// broadcast. It runs only with MINZO_REGISTRY_TESTS=1.
func TestRealRegistry(t *testing.T) {
	if os.Getenv("MINZO_REGISTRY_TESTS") != "1" {
		t.Skip("set MINZO_REGISTRY_TESTS=1 to write HKCU\\Software\\MinzoPluginTests")
	}
	task.Out = io.Discard
	const base, path = `Software\MinzoPluginTests`, `Software\MinzoPluginTests\Env`
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	k.Close()
	t.Cleanup(func() {
		for _, p := range []string{path, base} {
			if err := registry.DeleteKey(registry.CURRENT_USER, p); err != nil {
				t.Error(err)
			}
		}
	})
	open := func(scope string, readOnly bool) (envStore, error) {
		return openKey(registry.CURRENT_USER, path, `HKCU\`+path, readOnly)
	}
	bc := func() error { return nil }
	steps := []struct {
		name         string
		inputs       map[string]string
		value        string
		expand, gone bool
	}{
		{"set", map[string]string{"VALUE": `C:\app`}, `C:\app`, false, false},
		{"expandable", map[string]string{"VALUE": `%TEMP%\app`}, `%TEMP%\app`, true, false},
		{"add entries", map[string]string{"PATHENTRIES": "C:\\a\nC:\\b"}, `%TEMP%\app;C:\a;C:\b`, true, false},
		{"remove an entry", map[string]string{"PATHENTRIES": `c:\A\`, "PATHACTION": "remove"}, `%TEMP%\app;C:\b`, true, false},
		{"delete", map[string]string{"STATE": "absent"}, "", false, true},
	}
	for _, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "MZ_TEST_VAR")
			for k, v := range st.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			for i, wantChanged := range []bool{true, false} {
				r := &task.Run{}
				if err := run(r, open, bc); err != nil {
					t.Fatal(err)
				}
				if r.Changed != wantChanged {
					t.Errorf("run %d changed %v, want %v", i+1, r.Changed, wantChanged)
				}
			}
			s, _ := open("", true)
			v, x, found, err := s.Get("mz_test_var")
			if err != nil || found == st.gone || v != st.value || x != st.expand {
				t.Errorf("read back %q expand %v found %v err %v", v, x, found, err)
			}
		})
	}
}
