// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
)

const (
	pathC = `\\?\Volume{5bc7b88f-4d79-46e4-a5ba-fd6f62eca256}\`
	pathE = `\\?\Volume{4b8c9e2a-5803-4766-b4c0-0610b131e2c5}\`
	pathR = `\\?\Volume{d04e6776-3793-4499-8062-5ff7fc281493}\`
	pathF = `\\?\Volume{7a1d2c3e-0b4f-4e5a-9c8d-1f2e3a4b5c6d}\`
)

// fake answers Volumes with vols, or err, and records each call.
type fake struct {
	vols  []json.RawMessage
	err   error
	calls []string
}

func (f *fake) Volumes() ([]json.RawMessage, error) {
	f.calls = append(f.calls, "Volumes")
	return f.vols, f.err
}

func vol(letter, path, label string) json.RawMessage {
	var l any
	if letter != "" {
		l = letter
	}
	b, _ := json.Marshal(map[string]any{"driveLetter": l, "path": path, "fileSystemLabel": label, "fileSystem": "NTFS", "allocationUnitSize": 4096})
	return b
}

func newFake() *fake {
	return &fake{vols: []json.RawMessage{vol("", pathR, "WINRE_DRV"), vol("C", pathC, "Windows"), vol("E", pathE, "Data"), vol("F", pathF, "Bob's $Data;1")}}
}

// outputs runs fn with the outputs captured.
func outputs(t *testing.T, fn func()) map[string]string {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	var b bytes.Buffer
	old := task.Out
	task.Out = &b
	defer func() { task.Out = old }()
	fn()
	un := strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")
	outs := map[string]string{}
	for _, line := range strings.Split(b.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[un.Replace(k)] = un.Replace(v)
		}
	}
	return outs
}

func setInputs(t *testing.T, in map[string]string) {
	for _, k := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
}

func TestSelect(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   map[string]string
		want string // labels
	}{
		{"all", nil, "WINRE_DRV Windows Data Bob's $Data;1"},
		// A label WinFormat gives may hold ' $ ; ` and ( ): only the characters no label can hold are refused.
		{"label with quote, dollar and semicolon", map[string]string{"label": "bob's $data;1"}, "Bob's $Data;1"},
		{"drive letter any case", map[string]string{"driveLetter": "e"}, "Data"},
		{"path", map[string]string{"path": pathC}, "Windows"},
		{"path without the last backslash, other case", map[string]string{"path": strings.ToUpper(strings.TrimSuffix(pathR, `\`))}, "WINRE_DRV"},
		{"label any case", map[string]string{"label": "winre_drv"}, "WINRE_DRV"},
		{"no such letter", map[string]string{"driveLetter": "Z"}, ""},
		{"no such label", map[string]string{"label": "Backup"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setInputs(t, tc.in)
			f := newFake()
			var err error
			outs := outputs(t, func() { err = run(f) })
			if err != nil {
				t.Fatal(err)
			}
			var r struct{ Volumes []key }
			if err := json.Unmarshal([]byte(outs["json"]), &r); err != nil {
				t.Fatal(err)
			}
			var labels []string
			for _, v := range r.Volumes {
				labels = append(labels, v.Label)
			}
			if got := strings.Join(labels, " "); got != tc.want {
				t.Fatalf("volumes %q, want %q", got, tc.want)
			}
			n := len(labels)
			if outs["count"] != strconv.Itoa(n) || outs["exists"] != strconv.FormatBool(n > 0) {
				t.Fatalf("outputs %v", outs)
			}
			if b, err := os.ReadFile(outs["resultFile"]); err != nil || string(b) != outs["json"] {
				t.Fatalf("result file %q (%v) differs from json", b, err)
			}
			if len(f.calls) != 1 {
				t.Fatalf("calls %q, want one read", f.calls)
			}
		})
	}
}

func TestEmptyIsAList(t *testing.T) {
	setInputs(t, nil)
	var err error
	outs := outputs(t, func() { err = run(&fake{}) })
	if err != nil || outs["json"] != `{"volumes":[]}` || outs["exists"] != "false" || outs["count"] != "0" {
		t.Fatalf("err %v, outputs %v", err, outs)
	}
}

func TestReadFails(t *testing.T) {
	setInputs(t, nil)
	for _, f := range []*fake{{err: errors.New("Access denied")}, {vols: []json.RawMessage{json.RawMessage(`[1]`)}}} {
		var err error
		outs := outputs(t, func() { err = run(f) })
		if err == nil || !strings.Contains(err.Error(), "read the volumes") || outs["resultFile"] != "" {
			t.Fatalf("err %v, outputs %v", err, outs)
		}
	}
}

func TestCheckOnlySame(t *testing.T) {
	setInputs(t, map[string]string{"label": "Data"})
	var jsons []string
	for _, c := range []string{"false", "true"} {
		t.Setenv("INPUT_CHECKONLY", c)
		outs := outputs(t, func() { infoout.Main(func() error { return run(newFake()) }) })
		if outs["changed"] != "false" {
			t.Fatalf("checkOnly %s: changed %q", c, outs["changed"])
		}
		jsons = append(jsons, outs["json"])
	}
	if jsons[0] != jsons[1] || jsons[0] == "" {
		t.Fatalf("results differ: %q", jsons)
	}
}
