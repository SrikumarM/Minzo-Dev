// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
)

// fake answers Disks with disks, or err, and records each call.
type fake struct {
	disks []json.RawMessage
	err   error
	calls []string
}

func (f *fake) Disks() ([]json.RawMessage, error) {
	f.calls = append(f.calls, "Disks")
	return f.disks, f.err
}

func disk(n int, style string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"number": n, "uniqueId": fmt.Sprintf("60022480ABCDEF%02d", n),
		"path":           fmt.Sprintf(`\\?\scsi#disk&ven_msft&prod_virtual_disk#%d#{53f56307-b6bf-11d0-94f2-00a0c91efb8b}`, n),
		"partitionStyle": style, "initialized": style != "RAW", "isOffline": style == "RAW"})
	return b
}

func newFake() *fake {
	return &fake{disks: []json.RawMessage{disk(0, "GPT"), disk(1, "RAW"), disk(2, "MBR"), disk(3, "RAW")}}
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
		name      string
		in        map[string]string
		want, raw string
	}{
		{"all", nil, "0 1 2 3", "2"},
		{"number", map[string]string{"diskNumber": "2"}, "2", "0"},
		{"number of a raw disk", map[string]string{"diskNumber": "1"}, "1", "1"},
		{"unique id any case", map[string]string{"uniqueid": "60022480abcdef03"}, "3", "1"},
		{"path any case", map[string]string{"path": `\\?\SCSI#DISK&VEN_MSFT&PROD_VIRTUAL_DISK#0#{53F56307-B6BF-11D0-94F2-00A0C91EFB8B}`}, "0", "0"},
		{"no such disk", map[string]string{"diskNumber": "9"}, "", "0"},
		{"no such unique id", map[string]string{"uniqueid": "eui.0000"}, "", "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setInputs(t, tc.in)
			f := newFake()
			var err error
			outs := outputs(t, func() { err = run(f) })
			if err != nil {
				t.Fatal(err)
			}
			var r struct{ Disks []key }
			if err := json.Unmarshal([]byte(outs["json"]), &r); err != nil {
				t.Fatal(err)
			}
			var nums []string
			for _, d := range r.Disks {
				nums = append(nums, strconv.Itoa(d.Number))
			}
			if got := strings.Join(nums, " "); got != tc.want {
				t.Fatalf("disks %q, want %q", got, tc.want)
			}
			n := len(nums)
			if outs["count"] != strconv.Itoa(n) || outs["exists"] != strconv.FormatBool(n > 0) || outs["uninitialized"] != tc.raw {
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
	if err != nil || outs["json"] != `{"disks":[]}` || outs["count"] != "0" || outs["uninitialized"] != "0" {
		t.Fatalf("err %v, outputs %v", err, outs)
	}
}

func TestReadFails(t *testing.T) {
	setInputs(t, nil)
	for _, f := range []*fake{{err: errors.New("the PowerShell module Storage is not installed")}, {disks: []json.RawMessage{json.RawMessage(`{"number":"x"}`)}}} {
		var err error
		outs := outputs(t, func() { err = run(f) })
		if err == nil || !strings.Contains(err.Error(), "read the disks") || outs["resultFile"] != "" {
			t.Fatalf("err %v, outputs %v", err, outs)
		}
	}
}

func TestCheckOnlySame(t *testing.T) {
	setInputs(t, map[string]string{"diskNumber": "1"})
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
