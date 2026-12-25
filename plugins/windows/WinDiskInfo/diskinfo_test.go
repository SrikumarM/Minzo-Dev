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
	"unicode/utf16"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
)

// fake answers Disks with disks, or err, and records each call with the details asked.
type fake struct {
	disks []json.RawMessage
	err   error
	calls []string
	asked []details
}

func (f *fake) Disks(d details) ([]json.RawMessage, error) {
	f.calls = append(f.calls, "Disks")
	f.asked = append(f.asked, d)
	return f.disks, f.err
}

func disk(n int) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"number": n, "uniqueId": fmt.Sprintf("eui.00253800000000%02d", n),
		"path": fmt.Sprintf(`\\?\scsi#disk&ven_nvme&prod_x#%d#{53f56307-b6bf-11d0-94f2-00a0c91efb8b}`, n), "partitions": []any{}})
	return b
}

func newFake() *fake { return &fake{disks: []json.RawMessage{disk(0), disk(1), disk(2)}} }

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
		want string
	}{
		{"all", nil, "0 1 2"},
		{"number", map[string]string{"diskNumber": "1"}, "1"},
		{"unique id any case", map[string]string{"uniqueId": "EUI.0025380000000002"}, "2"},
		{"path any case", map[string]string{"path": `\\?\SCSI#DISK&VEN_NVME&PROD_X#0#{53F56307-B6BF-11D0-94F2-00A0C91EFB8B}`}, "0"},
		{"no such disk", map[string]string{"diskNumber": "5"}, ""},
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

func TestFilter(t *testing.T) {
	all := details{true, true, true, true, true}
	for in, want := range map[string]details{
		"":                             all,
		"none":                         {},
		" None ":                       {},
		"partitions":                   {Partitions: true},
		"volumes":                      {Partitions: true, Volumes: true},
		"physicalDisk, virtualdisk":    {PhysicalDisk: true, VirtualDisk: true},
		"win32DiskDrive\n\npartitions": {Partitions: true, Win32DiskDrive: true},
		"partitions,volumes,physicalDisk,virtualDisk,win32DiskDrive": all,
	} {
		setInputs(t, map[string]string{"filter": in})
		f := newFake()
		outputs(t, func() {
			if err := run(f); err != nil {
				t.Errorf("filter %q: %v", in, err)
			}
		})
		if len(f.asked) != 1 || f.asked[0] != want {
			t.Errorf("filter %q asked %+v, want %+v", in, f.asked, want)
		}
	}
}

// TestBigResult: many disks go only to resultFile, with count still set.
func TestBigResult(t *testing.T) {
	setInputs(t, nil)
	f := &fake{}
	pad := strings.Repeat("x", 1000)
	for i := range 40 {
		b, _ := json.Marshal(map[string]any{"number": i, "location": pad})
		f.disks = append(f.disks, b)
	}
	outs := outputs(t, func() {
		if err := run(f); err != nil {
			t.Fatal(err)
		}
	})
	if _, ok := outs["json"]; ok || outs["count"] != "40" || outs["resultFile"] == "" {
		t.Fatalf("outputs %v", outs)
	}
}

func TestEmptyIsAList(t *testing.T) {
	setInputs(t, nil)
	var err error
	outs := outputs(t, func() { err = run(&fake{}) })
	if err != nil || outs["json"] != `{"disks":[]}` || outs["exists"] != "false" {
		t.Fatalf("err %v, outputs %v", err, outs)
	}
}

func TestReadFails(t *testing.T) {
	setInputs(t, nil)
	for _, f := range []*fake{{err: errors.New("Access denied")}, {disks: []json.RawMessage{json.RawMessage(`{"number":true}`)}}} {
		var err error
		outs := outputs(t, func() { err = run(f) })
		if err == nil || !strings.Contains(err.Error(), "read the disks") || outs["resultFile"] != "" {
			t.Fatalf("err %v, outputs %v", err, outs)
		}
	}
}

func TestCheckOnlySame(t *testing.T) {
	setInputs(t, map[string]string{"diskNumber": "2"})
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

// TestScriptFitsCommandLine: winps sends the script base64-encoded as UTF-16 on a command line of at
// most 32000 characters, its own wrapper included; keep the script well under that.
func TestScriptFitsCommandLine(t *testing.T) {
	if n := (len(utf16.Encode([]rune(diskScript)))*2 + 2) / 3 * 4; n > 26000 {
		t.Fatalf("diskScript is %d characters encoded; it leaves too little room for the wrapper", n)
	}
}
