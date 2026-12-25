// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: opening the hive, KeyExists, HasSubkeys and Get are the reads allowed.
func TestInvalidInputs(t *testing.T) {
	app := `HKCU\Software\App`
	hiveFile := filepath.Join(t.TempDir(), "NTUSER.DAT")
	if err := os.WriteFile(hiveFile, []byte("regf"), 0o644); err != nil {
		t.Fatal(err)
	}
	val := func(typ, data string) map[string]string {
		return map[string]string{"path": app, "name": "N", "type": typ, "data": data}
	}
	cases := []checktest.Case{
		{"path missing", map[string]string{}, "path is required"},
		{"path empty", map[string]string{"path": ""}, "path is required"},
		{"path spaces", map[string]string{"path": "   "}, "path is required"},
		{"path newline only", map[string]string{"path": "\n"}, "path is required"},
		{"no hive", map[string]string{"path": `Software\App`}, "the path"},
		{"unknown hive", map[string]string{"path": `HKCC\Software`}, "the path"},
		{"hive with a suffix", map[string]string{"path": `HKLM2\Software`}, "the path"},
		{"forward slashes", map[string]string{"path": "HKCU/Software/App"}, "the path"},
		{"bare hive", map[string]string{"path": "HKLM"}, "the path"},
		{"bare hive with a value", map[string]string{"path": `HKCU:\`, "name": "N", "data": "x"}, "the path"},
		{"bare long hive absent", map[string]string{"path": `HKEY_LOCAL_MACHINE\`, "state": "absent", "deleteKeyRecursive": "true"}, "the path"},
		{"delete HKLM SOFTWARE", map[string]string{"path": `HKLM\SOFTWARE`, "state": "absent", "deleteKeyRecursive": "true"}, `HKLM\SOFTWARE is refused`},
		{"delete HKCU Software", map[string]string{"path": `HKCU:\Software\`, "state": "absent", "deleteKeyRecursive": "true"}, `HKCU\Software is refused`},
		{"delete HKU key", map[string]string{"path": `HKU\.DEFAULT`, "state": "absent", "deleteKeyRecursive": "true"}, `HKU\.DEFAULT is refused`},
		{"delete HKCR CLSID", map[string]string{"path": `HKCR\CLSID`, "state": "absent", "deleteKeyRecursive": "true"}, `HKCR\CLSID is refused`},
		{"delete HKCR star", map[string]string{"path": `HKCR\*`, "state": "absent", "deleteKeyRecursive": "true"}, `HKCR\* is refused`},
		{"delete HKCR .exe", map[string]string{"path": `HKCR\.exe`, "state": "absent", "deleteKeyRecursive": "true"}, `HKCR\.exe is refused`},
		{"delete HKCR exefile", map[string]string{"path": `HKCR\exefile`, "state": "absent"}, `HKCR\exefile is refused`},
		{"dot dot segments", map[string]string{"path": `HKCU\Software\App\..\..\Other`, "state": "absent", "deleteKeyRecursive": "true"}, "the path"},
		{"dot segment", map[string]string{"path": `HKCU\Software\.\App`}, "the path"},
		{"empty key name", map[string]string{"path": `HKCU\Software\\App`}, "the path"},
		{"key name too long", map[string]string{"path": `HKCU\Software\` + strings.Repeat("k", 256)}, "the path"},
		{"path with a new line", map[string]string{"path": app + "\n" + `HKLM\SOFTWARE`}, "the input path"},
		{"name with a new line", map[string]string{"path": app, "name": "a\nb", "data": "x"}, "the input name"},
		{"dword word", val("dword", "abc"), "the data"},
		{"dword negative", val("dword", "-1"), "the data"},
		{"dword overflow", val("dword", "4294967296"), "the data"},
		{"dword fraction", val("dword", "1.5"), "the data"},
		{"dword empty", val("dword", ""), "the data"},
		{"qword overflow", val("qword", "18446744073709551616"), "the data"},
		{"qword payload", val("qword", "1;Write-Output INJECTED"), "the data"},
		{"binary odd length", val("binary", "abc"), "the data"},
		{"binary not hex", val("binary", "zz 01"), "the data"},
		{"binary bad 0x", val("binary", "0x1g"), "the data"},
		{"type unknown", val("reg_sz", "x"), "the input type"},
		{"view 16", map[string]string{"path": app, "view": "16"}, "the input view"},
		{"state unknown", map[string]string{"path": app, "state": "deleted"}, "the input state"},
		{"deleteKeyRecursive yes", map[string]string{"path": app, "state": "absent", "deleteKeyRecursive": "yes"}, "deleteKeyRecursive"},
		{"data without a name", map[string]string{"path": app, "data": "x"}, "no value name"},
		{"data with absent", map[string]string{"path": app, "name": "Port", "data": "8080", "state": "absent"}, "the input data"},
		{"deleteKey yes", map[string]string{"path": app, "state": "absent", "deleteKey": "yes"}, "the input deleteKey"},
		{"deleteKey false with a value name", map[string]string{"path": app, "name": "Port", "state": "absent", "deleteKey": "false"}, "the input deleteKey"},
		{"deleteKey false with present", map[string]string{"path": app, "deleteKey": "false"}, "the input deleteKey"},
		{"hive relative", map[string]string{"path": `HKLM\MinzoHive\App`, "hive": "NTUSER.DAT"}, "the input hive"},
		{"hive dot dot", map[string]string{"path": `HKLM\MinzoHive\App`, "hive": hiveFile + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "x"}, "the input hive"},
		{"hive with a new line", map[string]string{"path": `HKLM\MinzoHive\App`, "hive": hiveFile + "\nx"}, "the input hive"},
		{"hive file missing", map[string]string{"path": `HKLM\MinzoHive\App`, "hive": hiveFile + ".nope"}, "the input hive"},
		{"hive is a folder", map[string]string{"path": `HKLM\MinzoHive\App`, "hive": filepath.Dir(hiveFile)}, "the input hive"},
		{"hive with a path outside it", map[string]string{"path": `HKLM\SOFTWARE\App`, "hive": hiveFile}, "the input hive"},
		{"hive with HKCU", map[string]string{"path": `HKCU\MinzoHive\App`, "hive": hiveFile}, "the input hive"},
		{"hive mount deleted", map[string]string{"path": `HKLM\MinzoHive`, "hive": hiveFile, "state": "absent", "deleteKeyRecursive": "true"}, "is refused"},
		{"key with subkeys not recursive", map[string]string{"path": app, "state": "absent"}, "deleteKeyRecursive"},
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		loadHive = func(file, _ string) (func() error, error) {
			f.calls = append(f.calls, "load "+file)
			return func() error { return nil }, nil
		}
		defer func() { loadHive = loadHiveFile }()
		err := run(r, func(string, string, bool) (store, error) { return f, nil })
		return f.calls, err
	})
}
