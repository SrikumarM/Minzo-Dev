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

// fake answers Partitions with parts, or err, and records each call.
type fake struct {
	parts []json.RawMessage
	err   error
	calls []string
}

func (f *fake) Partitions() ([]json.RawMessage, error) {
	f.calls = append(f.calls, "Partitions")
	return f.parts, f.err
}

func part(disk, num int, letter string) json.RawMessage {
	l := "null"
	if letter != "" {
		l = `"` + letter + `"`
	}
	b, _ := json.Marshal(map[string]any{"diskNumber": disk, "partitionNumber": num, "driveLetter": json.RawMessage(l), "size": 1024})
	return b
}

func newFake() *fake {
	return &fake{parts: []json.RawMessage{part(0, 1, ""), part(0, 2, ""), part(0, 3, "C"), part(1, 1, "E"), part(1, 2, "F")}}
}

// outputs runs fn with the outputs captured; it returns them and the log text.
func outputs(t *testing.T, fn func()) (map[string]string, string) {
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
	return outs, b.String()
}

func setInputs(t *testing.T, in map[string]string) {
	for _, k := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
}

// numbers returns disk/partition pairs of the json output.
func numbers(t *testing.T, js string) []string {
	var r struct{ Partitions []key }
	if err := json.Unmarshal([]byte(js), &r); err != nil {
		t.Fatalf("json output %q: %v", js, err)
	}
	var out []string
	for _, k := range r.Partitions {
		out = append(out, fmt.Sprintf("%d/%d", k.DiskNumber, k.PartitionNumber))
	}
	return out
}

func TestSelect(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   map[string]string
		want string
	}{
		{"all", nil, "0/1 0/2 0/3 1/1 1/2"},
		{"one disk", map[string]string{"diskNumber": "1"}, "1/1 1/2"},
		{"partition on every disk", map[string]string{"partitionNumber": "1"}, "0/1 1/1"},
		{"disk and partition", map[string]string{"diskNumber": "0", "partitionNumber": "3"}, "0/3"},
		{"drive letter any case", map[string]string{"driveLetter": "e"}, "1/1"},
		{"no such disk", map[string]string{"diskNumber": "7"}, ""},
		{"no such letter", map[string]string{"driveLetter": "Z"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setInputs(t, tc.in)
			f := newFake()
			var err error
			outs, _ := outputs(t, func() { err = run(f) })
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(numbers(t, outs["json"]), " "); got != tc.want {
				t.Fatalf("partitions %q, want %q", got, tc.want)
			}
			n := len(strings.Fields(tc.want))
			if outs["count"] != strconv.Itoa(n) || outs["exists"] != strconv.FormatBool(n > 0) {
				t.Fatalf("outputs %v", outs)
			}
			b, err := os.ReadFile(outs["resultFile"])
			if err != nil || string(b) != outs["json"] {
				t.Fatalf("result file %q (%v) differs from json %q", b, err, outs["json"])
			}
			if len(f.calls) != 1 {
				t.Fatalf("calls %q, want one read", f.calls)
			}
		})
	}
}

// TestEmptyIsAList: no partitions gives [] and not null.
func TestEmptyIsAList(t *testing.T) {
	setInputs(t, nil)
	var err error
	outs, _ := outputs(t, func() { err = run(&fake{}) })
	if err != nil || outs["json"] != `{"partitions":[]}` || outs["exists"] != "false" {
		t.Fatalf("err %v, outputs %v", err, outs)
	}
}

func TestReadFails(t *testing.T) {
	setInputs(t, nil)
	for _, f := range []*fake{{err: errors.New("the PowerShell module Storage is not installed")}, {parts: []json.RawMessage{json.RawMessage(`"x"`)}}} {
		var err error
		outs, _ := outputs(t, func() { err = run(f) })
		if err == nil || !strings.Contains(err.Error(), "read the partitions") || outs["resultFile"] != "" {
			t.Fatalf("err %v, outputs %v", err, outs)
		}
	}
}

// TestCheckOnlySame: checkOnly true gives the same result as a real run, and changed is false both times.
func TestCheckOnlySame(t *testing.T) {
	setInputs(t, map[string]string{"diskNumber": "1"})
	var jsons []string
	for _, c := range []string{"false", "true"} {
		t.Setenv("INPUT_CHECKONLY", c)
		outs, _ := outputs(t, func() { infoout.Main(func() error { return run(newFake()) }) })
		if outs["changed"] != "false" {
			t.Fatalf("checkOnly %s: changed %q", c, outs["changed"])
		}
		jsons = append(jsons, outs["json"])
	}
	if jsons[0] != jsons[1] || jsons[0] == "" {
		t.Fatalf("results differ: %q", jsons)
	}
}
