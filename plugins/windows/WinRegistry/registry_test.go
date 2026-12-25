// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fakeStore keeps keys by path and values by path + "|" + name.
type fakeStore struct {
	keys   map[string]bool
	values map[string]value
	calls  []string
}

func (f *fakeStore) KeyExists(p string) (bool, error) { return f.keys[p], nil }
func (f *fakeStore) HasSubkeys(p string) (bool, error) {
	for k := range f.keys {
		if strings.HasPrefix(k, p+`\`) {
			return true, nil
		}
	}
	return false, nil
}
func (f *fakeStore) Get(p, n string) (value, bool, error) {
	v, ok := f.values[p+"|"+n]
	return v, ok, nil
}
func (f *fakeStore) CreateKey(p string) error {
	f.keys[p] = true
	f.calls = append(f.calls, "create "+p)
	return nil
}
func (f *fakeStore) Set(p, n string, v value) error {
	f.values[p+"|"+n] = v
	f.calls = append(f.calls, "set "+n+"="+v.Type+":"+v.Data)
	return nil
}
func (f *fakeStore) DeleteValue(p, n string) error {
	delete(f.values, p+"|"+n)
	f.calls = append(f.calls, "delete value "+n)
	return nil
}
func (f *fakeStore) DeleteKey(p string, recursive bool) error {
	for k := range f.keys {
		if k == p || strings.HasPrefix(k, p+`\`) {
			delete(f.keys, k)
		}
	}
	f.calls = append(f.calls, "delete key "+p)
	return nil
}
func (f *fakeStore) Close() {}

func newFake() *fakeStore {
	return &fakeStore{keys: map[string]bool{"": true, "Software": true, `Software\App`: true, `Software\App\Sub`: true},
		values: map[string]value{`Software\App|Port`: {"dword", "8080"}, `Software\App|`: {"string", "hello"}}}
}

// runTwice runs the task, then again on the state the first run left, which must change nothing.
func runTwice(t *testing.T, f *fakeStore, inputs map[string]string, checkOnly bool) (calls string, changed bool, err error) {
	t.Helper()
	for k, v := range inputs {
		t.Setenv("INPUT_"+k, v)
	}
	open := func(hive, view string, readOnly bool) (store, error) {
		if readOnly != checkOnly || hive != "HKCU" {
			t.Errorf("open %s view %s readOnly %v", hive, view, readOnly)
		}
		return f, nil
	}
	r := &task.Run{CheckOnly: checkOnly}
	if err = run(r, open); err != nil {
		return "", false, err
	}
	calls = strings.Join(f.calls, "|")
	if !checkOnly {
		f.calls = nil
		again := &task.Run{}
		if err := run(again, open); err != nil || again.Changed || len(f.calls) > 0 {
			t.Errorf("second run changed %v calls %v err %v", again.Changed, f.calls, err)
		}
	}
	return calls, r.Changed, nil
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name      string
		inputs    map[string]string
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"create a key", map[string]string{"PATH": `HKCU:\Software\New\Deep`}, false, `create Software\New\Deep`, true},
		{"key exists", map[string]string{"PATH": `HKEY_CURRENT_USER\Software\App\`}, false, "", false},
		{"same dword in hex", map[string]string{"PATH": `HKCU\Software\App`, "NAME": "Port", "TYPE": "dword", "DATA": "0x1F90"}, false, "", false},
		{"other dword", map[string]string{"PATH": `HKCU\Software\App`, "NAME": "Port", "TYPE": "dword", "DATA": "80"}, false, "set Port=dword:80", true},
		{"same number as qword is a change", map[string]string{"PATH": `HKCU\Software\App`, "NAME": "Port", "TYPE": "qword", "DATA": "8080"}, false, "set Port=qword:8080", true},
		{"default value", map[string]string{"PATH": `HKCU\Software\App`, "NAME": "(default)", "DATA": "hello"}, false, "", false},
		{"string kept exactly", map[string]string{"PATH": `HKCU\Software\App`, "NAME": "(Default)", "DATA": "hello "}, false, "set =string:hello ", true},
		{"the final line break of a block is dropped", map[string]string{"PATH": `HKCU\Software\App`, "NAME": "(Default)", "DATA": "hello\n"}, false, "", false},
		{"the final CRLF of a block is dropped", map[string]string{"PATH": `HKCU\Software\App`, "NAME": "Dir", "DATA": "C:\\Tools\r\n"}, false, `set Dir=string:C:\Tools`, true},
		{"value in a new key", map[string]string{"PATH": `HKCU\Software\X`, "NAME": "Dir", "TYPE": "expandstring", "DATA": `%TEMP%\x`}, false, `create Software\X|set Dir=expandstring:%TEMP%\x`, true},
		{"multistring", map[string]string{"PATH": `HKCU\Software\App`, "NAME": "List", "TYPE": "multistring", "DATA": "a, b\r\n\r\nc\n"}, false, "set List=multistring:a, b\nc", true},
		{"binary", map[string]string{"PATH": `HKCU\Software\App`, "NAME": "Blob", "TYPE": "binary", "DATA": "0x01,A2 ff"}, false, "set Blob=binary:01a2ff", true},
		{"delete a value", map[string]string{"PATH": `HKCU\Software\App`, "NAME": "Port", "STATE": "absent"}, false, "delete value Port", true},
		{"absent value", map[string]string{"PATH": `HKCU\Software\App`, "NAME": "Nope", "STATE": "absent"}, false, "", false},
		{"absent value in an absent key", map[string]string{"PATH": `HKCU\Software\Nope`, "NAME": "Nope", "STATE": "absent"}, false, "", false},
		{"delete a key", map[string]string{"PATH": `HKCU\Software\App\Sub`, "STATE": "absent"}, false, `delete key Software\App\Sub`, true},
		{"delete a key with subkeys", map[string]string{"PATH": `HKCU\Software\App`, "STATE": "absent", "DELETEKEYRECURSIVE": "true"}, false, `delete key Software\App`, true},
		{"absent key", map[string]string{"PATH": `HKCU\Software\Nope`, "STATE": "absent"}, false, "", false},
		{"checkOnly in a new key", map[string]string{"PATH": `HKCU\Software\X`, "NAME": "N", "DATA": "1", "TYPE": "dword"}, true, "", true},
		{"checkOnly delete", map[string]string{"PATH": `HKCU\Software\App`, "STATE": "absent", "DELETEKEYRECURSIVE": "true"}, true, "", true},
		{"deleteKey false empties the default value", map[string]string{"PATH": `HKCU\Software\App`, "STATE": "absent", "DELETEKEY": "false"}, false, "delete value ", true},
		{"deleteKey false without a default value", map[string]string{"PATH": `HKCU\Software\App\Sub`, "STATE": "absent", "DELETEKEY": "false"}, false, "", false},
		{"deleteKey false on an absent key", map[string]string{"PATH": `HKCU\Software\Nope`, "STATE": "absent", "DELETEKEY": "false"}, false, "", false},
		{"deleteKey true deletes the key", map[string]string{"PATH": `HKCU\Software\App\Sub`, "STATE": "absent", "DELETEKEY": "true"}, false, `delete key Software\App\Sub`, true},
		{"checkOnly nothing to do", map[string]string{"PATH": `HKCU\Software\App`, "NAME": "Port", "TYPE": "dword", "DATA": "8080"}, true, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake()
			calls, changed, err := runTwice(t, f, tt.inputs, tt.checkOnly)
			if err != nil {
				t.Fatal(err)
			}
			if calls != tt.calls || changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", calls, changed, tt.calls, tt.changed)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	for want, inputs := range map[string]map[string]string{
		"path is required":         {},
		"does not start with HKLM": {"PATH": `HKXX\Software`},
		"empty key name":           {"PATH": `HKCU\Software\\App`},
		"not a dword":              {"PATH": `HKCU\Software\App`, "NAME": "N", "TYPE": "dword", "DATA": "4294967296"},
		"not a qword":              {"PATH": `HKCU\Software\App`, "NAME": "N", "TYPE": "qword", "DATA": "-1"},
		"not hex bytes":            {"PATH": `HKCU\Software\App`, "NAME": "N", "TYPE": "binary", "DATA": "abc"},
		"no value name":            {"PATH": `HKCU\Software\App`, "DATA": "x"},
		"not one of":               {"PATH": `HKCU\Software\App`, "VIEW": "16"},
		"subkeys":                  {"PATH": `HKCU\Software\App`, "STATE": "absent"},
		"straight under one":       {"PATH": `HKCU\Software`, "STATE": "absent", "DELETEKEYRECURSIVE": "true"},
		"is refused":               {"PATH": `HKLM:\`, "STATE": "absent"},
	} {
		t.Run(want, func(t *testing.T) {
			for k, v := range inputs {
				t.Setenv("INPUT_"+k, v)
			}
			err := run(&task.Run{}, func(string, string, bool) (store, error) { return newFake(), nil })
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err %v, want %q", err, want)
			}
		})
	}
}

// closeStore records Close, to show the hive is unloaded only after every handle is closed.
type closeStore struct {
	*fakeStore
	log *[]string
}

func (c closeStore) Close() { *c.log = append(*c.log, "close") }

func TestHive(t *testing.T) {
	task.Out = io.Discard
	file := filepath.Join(t.TempDir(), "NTUSER.DAT")
	if err := os.WriteFile(file, []byte("regf"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer func() { loadHive = loadHiveFile }()
	for _, tt := range []struct {
		name            string
		checkOnly       bool
		loadErr, unload error
		want            string
		wantErr         string
	}{
		{"set a value in the hive", false, nil, nil, `load ` + file + ` MinzoHive|open HKLM|create MinzoHive\Software\App|set Port=dword:1|close|unload`, ""},
		{"checkOnly loads to read", true, nil, nil, `load ` + file + ` MinzoHive|open HKLM|close|unload`, ""},
		{"a failed load opens nothing", false, errors.New("in use"), nil, `load ` + file + ` MinzoHive`, "in use"},
		{"a failed unload fails the step", false, nil, errors.New("busy"), `load ` + file + ` MinzoHive|open HKLM|create MinzoHive\Software\App|set Port=dword:1|close|unload`, "unload the hive file"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var log []string
			f := newFake()
			f.keys["MinzoHive"] = true
			loadHive = func(file, mount string) (func() error, error) {
				log = append(log, "load "+file+" "+mount)
				if tt.loadErr != nil {
					return nil, tt.loadErr
				}
				return func() error { log = append(log, "unload"); return tt.unload }, nil
			}
			for k, v := range map[string]string{"PATH": `HKLM:\MinzoHive\Software\App`, "NAME": "Port", "TYPE": "dword", "DATA": "1", "HIVE": file} {
				t.Setenv("INPUT_"+k, v)
			}
			r := &task.Run{CheckOnly: tt.checkOnly}
			err := run(r, func(hive, view string, readOnly bool) (store, error) {
				log = append(log, "open "+hive)
				return closeStore{f, &log}, nil
			})
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("err %v, want %q", err, tt.wantErr)
			}
			// The fake store's calls go to f.calls; merge them in order for the check.
			got := strings.Join(log, "|")
			if len(f.calls) > 0 {
				got = strings.Replace(got, "open HKLM|", "open HKLM|"+strings.Join(f.calls, "|")+"|", 1)
			}
			if got != tt.want {
				t.Errorf("calls %q\nwant  %q", got, tt.want)
			}
		})
	}
}
