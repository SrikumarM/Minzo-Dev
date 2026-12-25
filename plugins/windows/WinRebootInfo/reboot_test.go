// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"

	"minzo.dev/plugins/internal/task"
)

// fake is HKLM: keys that exist, values by "path\name", and paths that give access denied.
type fake struct {
	keys   map[string]bool
	values map[string]value
	denied map[string]bool
	reads  int
}

var errDenied = errors.New("Access is denied.")

func (f *fake) KeyExists(p string) (bool, error) {
	f.reads++
	if f.denied[p] {
		return false, errDenied
	}
	return f.keys[p], nil
}

func (f *fake) Value(p, name string) (value, bool, error) {
	f.reads++
	if f.denied[p] {
		return value{}, false, errDenied
	}
	v, ok := f.values[p+`\`+name]
	return v, ok, nil
}

// multi encodes strings as REG_MULTI_SZ: each ended by NUL, then the empty string that ends the list.
func multi(s ...string) value {
	var b []byte
	for _, c := range utf16.Encode([]rune(strings.Join(s, "\x00") + "\x00\x00")) {
		b = append(b, byte(c), byte(c>>8))
	}
	return value{7, b}
}

func named(n string) value { v := multi(n); v.Type = 1; return v }

// clean is a machine with nothing pending.
func clean() *fake {
	return &fake{keys: map[string]bool{}, denied: map[string]bool{}, values: map[string]value{
		activeName + `\ComputerName`:                   named("MINZO-PC"),
		nextName + `\ComputerName`:                     named("minzo-pc"), // names compare without case
		`SOFTWARE\Microsoft\Updates\UpdateExeVolatile`: {4, []byte{0, 0, 0, 0}},
	}}
}

func capture(t *testing.T, f *fake) (map[string]string, string, result) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = os.Stdout }()
	if err := run(f); err != nil {
		t.Fatal(err)
	}
	outs, logs := map[string]string{}, ""
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[k] = strings.ReplaceAll(v, "%5D", "]")
		} else if line != "" {
			logs += line + "\n"
		}
	}
	var res result
	b, _ := os.ReadFile(outs["resultFile"])
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatal(err)
	}
	return outs, logs, res
}

func TestNothingPending(t *testing.T) {
	outs, logs, res := capture(t, clean())
	if outs["rebootRequired"] != "false" || outs["reasons"] != "" || !strings.Contains(logs, "No restart is pending") {
		t.Fatalf("outputs %v, logs %q", outs, logs)
	}
	if res.ComputerName != "MINZO-PC" || res.PendingName != "" || len(res.Unreadable) != 0 {
		t.Fatalf("result %+v", res)
	}
	if !strings.Contains(outs["json"], `"reasons":[]`) || !strings.Contains(outs["json"], `"pendingFileRenames":[]`) {
		t.Fatalf("empty lists must be [] in json, not null: %s", outs["json"])
	}
}

func TestEachMarker(t *testing.T) {
	for _, tc := range []struct {
		id  string
		set func(f *fake)
	}{
		{"componentServicing", func(f *fake) { f.keys[cbs+`\RebootPending`] = true }},
		{"componentServicingInProgress", func(f *fake) { f.keys[cbs+`\RebootInProgress`] = true }},
		{"componentServicingPackages", func(f *fake) { f.keys[cbs+`\PackagesPending`] = true }},
		{"windowsUpdate", func(f *fake) { f.keys[autoUpdate+`\RebootRequired`] = true }},
		{"windowsUpdatePostReboot", func(f *fake) { f.keys[autoUpdate+`\PostRebootReporting`] = true }},
		{"serverManager", func(f *fake) { f.keys[`SOFTWARE\Microsoft\ServerManager\CurrentRebootAttempts`] = true }},
		{"domainJoin", func(f *fake) { f.values[netlogon+`\JoinDomain`] = value{4, []byte{1, 0, 0, 0}} }},
		{"domainJoin", func(f *fake) { f.values[netlogon+`\AvoidSpnSet`] = value{4, []byte{0, 0, 0, 0}} }},
		{"updateExe", func(f *fake) { f.values[`SOFTWARE\Microsoft\Updates\UpdateExeVolatile`] = value{4, []byte{1, 0, 0, 0}} }},
		{"dvdRebootSignal", func(f *fake) {
			f.values[`SOFTWARE\Microsoft\Windows\CurrentVersion\RunOnce\DVDRebootSignal`] = value{3, []byte{2, 0, 0, 0}}
		}},
		{"pendingFileRename", func(f *fake) { f.values[sessionMgr+`\PendingFileRenameOperations`] = multi(`\??\C:\a.tmp`, "") }},
		{"pendingFileRename", func(f *fake) { f.values[sessionMgr+`\PendingFileRenameOperations2`] = multi(`\??\C:\a`, `\??\C:\b`) }},
		{"computerRename", func(f *fake) { f.values[nextName+`\ComputerName`] = named("MINZO-NEW") }},
	} {
		f := clean()
		tc.set(f)
		outs, _, _ := capture(t, f)
		if outs["rebootRequired"] != "true" || outs["reasons"] != tc.id {
			t.Errorf("%s: outputs %v", tc.id, outs)
		}
	}
}

func TestAllAtOnce(t *testing.T) {
	f := clean()
	f.keys[cbs+`\RebootPending`] = true
	f.values[netlogon+`\JoinDomain`] = value{4, []byte{1, 0, 0, 0}}
	f.values[netlogon+`\AvoidSpnSet`] = value{4, []byte{1, 0, 0, 0}} // the same reason once
	f.values[nextName+`\ComputerName`] = named("MINZO-NEW")
	f.values[sessionMgr+`\PendingFileRenameOperations`] = multi(`\??\C:\old.dll`, `!\??\C:\new.dll`, `\??\C:\gone.tmp`, "")
	outs, _, res := capture(t, f)
	if outs["reasons"] != "componentServicing,domainJoin,pendingFileRename,computerRename" {
		t.Fatalf("reasons %q", outs["reasons"])
	}
	want := []rename{{`C:\old.dll`, `!C:\new.dll`}, {`C:\gone.tmp`, ""}}
	if !reflect.DeepEqual(res.PendingFileRenames, want) || res.PendingName != "MINZO-NEW" {
		t.Fatalf("result %+v", res)
	}
}

func TestEmptyRenameListIsNotPending(t *testing.T) {
	f := clean()
	f.values[sessionMgr+`\PendingFileRenameOperations`] = value{7, []byte{0, 0}}
	if outs, _, _ := capture(t, f); outs["rebootRequired"] != "false" {
		t.Fatalf("an empty list counted: %v", outs)
	}
}

func TestUnreadable(t *testing.T) {
	f := clean()
	f.denied[cbs+`\RebootPending`] = true
	f.denied[sessionMgr] = true
	outs, logs, res := capture(t, f)
	if outs["rebootRequired"] != "false" || len(res.Unreadable) != 3 || strings.Count(logs, "type=warning") != 3 {
		t.Fatalf("outputs %v, unreadable %q, logs %q", outs, res.Unreadable, logs)
	}
}

func TestMultiString(t *testing.T) {
	enc := func(s string) []byte {
		var b []byte
		for _, c := range utf16.Encode([]rune(s)) {
			b = append(b, byte(c), byte(c>>8))
		}
		return b
	}
	for in, want := range map[string][]string{
		"a\x00\x00b\x00c\x00\x00": {"a", "", "b", "c"}, // the empty string in the middle stays
		"a\x00\x00\x00":           {"a", ""},           // a last delete
		"a\x00b\x00":              {"a", "b"},          // no list end
		"a\x00\x00":               {"a", ""},
		"":                        {},
	} {
		if got := multiString(enc(in)); !reflect.DeepEqual(got, want) && !(len(got) == 0 && len(want) == 0) {
			t.Errorf("multiString(%q) = %q, want %q", in, got, want)
		}
	}
	if got := renames([]string{`\??\C:\x`}); len(got) != 1 || got[0] != (rename{`C:\x`, ""}) {
		t.Errorf("an odd list: %v", got)
	}
}

// FuzzParsers: any value data gives a list or nothing, never a panic.
func FuzzParsers(f *testing.F) {
	f.Add(multi(`\??\C:\a`, "", `\??\C:\b`, `!\??\C:\c`).Data)
	f.Add([]byte{0})
	f.Fuzz(func(t *testing.T, b []byte) {
		renames(multiString(b))
		number(value{4, b})
		str(value{1, b})
	})
}
