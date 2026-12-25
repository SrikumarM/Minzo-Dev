// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// FuzzInputs: no panic; a check-only run makes no changing call and opens the hive for reading only; a real
// run that worked changes nothing the second time. In the hive input, {hive} is a hive file in a temp folder;
// loading it is a fake.
func FuzzInputs(f *testing.F) {
	for _, s := range [][9]string{
		{`HKCU\Software\App`, "Port", "8080", "dword", "", "", "", "", ""},
		{`HKCU:\Software\App`, "(Default)", "hi", "", "", "", "", "", "32"},
		{`HKEY_CURRENT_USER\Software\New\Key`, "List", "a\r\nb\n\nc\n", "multistring", "present", "", "", "", "64"},
		{`HKLM\Software\App`, "Blob", "0x01, a2 FF", "binary", "", "", "", "", ""},
		{`HKCU\Software\App`, "Q", "0xffffffffffffffff", "qword", "", "", "", "", ""},
		{`HKCU\Software\App`, "", "", "", "absent", "true", "", "", ""},
		{`HKCU\Software\App`, "", "", "", "absent", "", "false", "", ""},
		{`HKCU\Software\App`, "Port", "", "", "absent", "", "", "", ""},
		{`HKLM\MinzoHive\Software\App`, "Port", "1", "dword", "", "", "", "{hive}", ""},
		{`HKLM\MinzoHive`, "", "", "", "absent", "true", "", "{hive}", ""},
		{`HKCR\.exe`, "", "", "", "absent", "true", "", "", ""},
		{`HKCU\Software\App\..\..\Other`, "a\nb", "-1", "reg_sz", "deleted", "yes", "yes", "NTUSER.DAT", "16"},
		{`HKCU\Software\App`, "x;echo INJECTED", "$(Write-Output INJECTED)", "expandstring", "", "", "", "", ""},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7], s[8], false)
	}
	f.Fuzz(func(t *testing.T, path, name, data, typ, state, recursive, deleteKey, hive, view string, checkOnly bool) {
		task.Out = io.Discard
		hiveFile := filepath.Join(t.TempDir(), "NTUSER.DAT")
		if err := os.WriteFile(hiveFile, []byte("regf"), 0o644); err != nil {
			t.Fatal(err)
		}
		in := map[string]string{"path": path, "name": name, "data": data, "type": typ, "state": state, "deleteKeyRecursive": recursive,
			"deleteKey": deleteKey, "hive": strings.ReplaceAll(hive, "{hive}", hiveFile), "view": view}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+task.EnvName(k), v)
		}
		loadHive = func(string, string) (func() error, error) { return func() error { return nil }, nil }
		defer func() { loadHive = loadHiveFile }()
		fk := newFake()
		fk.keys["MinzoHive"], fk.keys[`MinzoHive\Software`] = true, true
		try := func(checkOnly bool) (*task.Run, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, func(_, _ string, readOnly bool) (store, error) {
				if readOnly != checkOnly {
					t.Fatalf("opened with readOnly %v in a run with checkOnly %v", readOnly, checkOnly)
				}
				return fk, nil
			})
			return r, err
		}
		_, err := try(checkOnly)
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("a check-only run made the calls %q", fk.calls)
		}
		if err == nil && !checkOnly {
			fk.calls = nil
			if r, err := try(false); err != nil || r.Changed || len(fk.calls) > 0 {
				t.Fatalf("second run: changed %v, calls %q, err %v", r.Changed, fk.calls, err)
			}
		}
	})
}
