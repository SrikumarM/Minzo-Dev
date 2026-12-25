// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

type fake struct {
	found     found
	searchErr error
	applyErr  error
	notAdmin  bool
	result    func(ids []string, install bool) applied
	calls     []string // changing calls only
	server    string
}

func (f *fake) Elevated() bool { return !f.notAdmin }

func (f *fake) Search(server string) (found, error) {
	f.server = server
	return f.found, f.searchErr
}

func (f *fake) Apply(server string, ids []string, install bool) (applied, error) {
	verb := "download"
	if install {
		verb = "install"
	}
	f.calls = append(f.calls, verb+" "+strings.Join(ids, ","))
	if f.applyErr != nil {
		return applied{}, f.applyErr
	}
	if f.result != nil {
		return f.result(ids, install), nil
	}
	var a applied
	for _, id := range ids {
		a.Updates = append(a.Updates, outcome{ID: id, Downloaded: true, Installed: install})
	}
	return a, nil
}

var security = category{Name: "Security Updates", ID: "0FA1201D-4330-4FA8-8AE9-B877473B6441"}

func offer() found {
	return found{Updates: []update{
		{ID: "u1", Title: "2026-12 Cumulative Update for Windows 11", KB: []string{"5034441"}, Categories: []category{security}},
		{ID: "u2", Title: "Update for Microsoft Defender", KB: []string{"2267602"}, Categories: []category{{Name: "Definition Updates"}}},
		{ID: "u3", Title: "Optional preview", KB: []string{"5000001"}, Categories: []category{{Name: "Critical Updates"}}, BrowseOnly: true, Downloaded: true},
		{ID: "u4", Title: "Hidden rollup", KB: []string{"5000002"}, Categories: []category{{Name: "Update Rollups"}}, Hidden: true},
	}}
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

func readResult(t *testing.T, out string) report {
	t.Helper()
	i := strings.Index(out, "variable=resultFile;isOutput=true]")
	if i < 0 {
		t.Fatalf("no resultFile output in %q", out)
	}
	path := strings.SplitN(out[i+len("variable=resultFile;isOutput=true]"):], "\n", 2)[0]
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rep report
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestRun(t *testing.T) {
	tests := []struct {
		name      string
		in        map[string]string
		checkOnly bool
		calls     string
		changed   bool
		out       []string
	}{
		{"default categories install the security and critical ones", nil, false, "install u1,u3", true,
			[]string{"foundCount;isOutput=true]2", "installedCount;isOutput=true]2", "failedCount;isOutput=true]0", "Left out Update for Microsoft Defender (u2): categoryNames", "Left out Hidden rollup (u4): hidden"}},
		{"searched changes nothing", map[string]string{"state": "searched"}, false, "", false, []string{"foundCount;isOutput=true]2", "installedCount;isOutput=true]0"}},
		{"checkOnly searches only", nil, true, "", true, []string{"Would install 2026-12 Cumulative", "Would install 2 updates (checkOnly)"}},
		{"checkOnly with searched is not a change", map[string]string{"state": "searched"}, true, "", false, nil},
		{"downloaded skips the downloaded one", map[string]string{"state": "downloaded"}, false, "download u1", true, []string{"installedCount;isOutput=true]1"}},
		{"star takes every category", map[string]string{"categoryNames": "*"}, false, "install u1,u2,u3", true, nil},
		{"spaces and case in names are ignored", map[string]string{"categoryNames": "definition updates"}, false, "install u2", true, nil},
		{"a category id matches", map[string]string{"categoryNames": "0fa1201d-4330-4fa8-8ae9-b877473b6441"}, false, "install u1", true, nil},
		{"skipOptional", map[string]string{"skipOptional": "true"}, false, "install u1", true, []string{"Left out Optional preview (u3): skipOptional"}},
		{"accept by KB", map[string]string{"acceptList": "KB5034441"}, false, "install u1", true, []string{"acceptList"}},
		{"accept by bare number", map[string]string{"acceptList": "5000001"}, false, "install u3", true, nil},
		{"accept by title pattern", map[string]string{"acceptList": "cumulative update for windows"}, false, "install u1", true, nil},
		{"reject by KB", map[string]string{"rejectList": "kb5000001"}, false, "install u1", true, []string{"rejectList"}},
		{"reject by pattern", map[string]string{"rejectList": "^2026-.. Cumulative"}, false, "install u3", true, nil},
		{"accept does not reach past categories", map[string]string{"acceptList": "Defender"}, false, "", false, []string{"foundCount;isOutput=true]0"}},
		{"server goes to the search", map[string]string{"serverSelection": "windowsupdate"}, false, "install u1,u3", true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			setInputs(t, tt.in)
			f := &fake{found: offer()}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
			for _, s := range tt.out {
				if !strings.Contains(out.String(), s) {
					t.Errorf("output lacks %q:\n%s", s, out.String())
				}
			}
		})
	}
}

func TestServerName(t *testing.T) {
	task.Out = &bytes.Buffer{}
	setInputs(t, map[string]string{"serverSelection": "MicrosoftUpdate", "state": "searched"})
	f := &fake{found: offer()}
	if err := run(&task.Run{}, f); err != nil || f.server != "microsoftUpdate" {
		t.Fatalf("server %q err %v", f.server, err)
	}
}

func TestSecondRunNothingToDo(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	setInputs(t, nil)
	f := &fake{found: found{Updates: []update{{ID: "u2", Title: "Defender", Categories: []category{{Name: "Definition Updates"}}}}}}
	r := &task.Run{}
	if err := run(r, f); err != nil || r.Changed || len(f.calls) > 0 {
		t.Fatalf("err %v changed %v calls %v", err, r.Changed, f.calls)
	}
}

func TestResultFileAndReboot(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	setInputs(t, nil)
	f := &fake{found: offer(), result: func(ids []string, install bool) applied {
		return applied{RebootRequired: true, Updates: []outcome{{ID: "u1", Downloaded: true, Installed: true}, {ID: "u3", Downloaded: true, HResult: -2145124318}}}
	}}
	r := &task.Run{}
	err := run(r, f)
	if err == nil || !strings.Contains(err.Error(), "1 of 2 updates failed") || !r.Changed {
		t.Fatalf("err %v changed %v", err, r.Changed)
	}
	for _, s := range []string{"rebootRequired;isOutput=true]true", "installedCount;isOutput=true]1", "failedCount;isOutput=true]1", "Failed to install Optional preview: error 0x80240022", "does not restart"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("output lacks %q:\n%s", s, out.String())
		}
	}
	rep := readResult(t, out.String())
	if len(rep.Updates) != 2 || !rep.Updates[0].Installed || rep.Updates[1].FailureHResult != "0x80240022" || len(rep.FilteredUpdates) != 2 ||
		strings.Join(rep.FilteredUpdates[1].FilteredReasons, ",") != "hidden" || rep.Updates[0].Categories[0] != "Security Updates" {
		t.Errorf("result %+v", rep)
	}
}

func TestMissingFromApplyIsFailed(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	setInputs(t, map[string]string{"acceptList": "KB5034441"})
	f := &fake{found: offer(), result: func([]string, bool) applied { return applied{} }}
	if err := run(&task.Run{}, f); err == nil || !strings.Contains(out.String(), "no longer offered") {
		t.Fatalf("err %v out %s", err, out.String())
	}
}

func TestRebootFlagFromSearch(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	setInputs(t, map[string]string{"state": "searched"})
	f := &fake{found: found{RebootRequired: true}}
	if err := run(&task.Run{}, f); err != nil || !strings.Contains(out.String(), "rebootRequired;isOutput=true]true") {
		t.Fatalf("err %v out %s", err, out.String())
	}
}

func TestErrors(t *testing.T) {
	task.Out = &bytes.Buffer{}
	setInputs(t, nil)
	f := &fake{found: offer(), searchErr: errors.New("0x8024402C")}
	if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), "search for updates: 0x8024402C") {
		t.Errorf("search error: %v", err)
	}
	f = &fake{found: offer(), notAdmin: true}
	r := &task.Run{}
	if err := run(r, f); err == nil || !strings.Contains(err.Error(), "administrator") || r.Changed || len(f.calls) > 0 {
		t.Errorf("not admin: %v changed %v", err, r.Changed)
	}
	// checkOnly works without administrator rights.
	r = &task.Run{CheckOnly: true}
	if err := run(r, f); err != nil || !r.Changed {
		t.Errorf("checkOnly not admin: %v", err)
	}
	f = &fake{found: offer(), applyErr: errors.New("the PowerShell script failed")}
	r = &task.Run{}
	if err := run(r, f); err == nil || !strings.Contains(err.Error(), "install 2 updates: the PowerShell script failed") || !r.Changed {
		t.Errorf("apply error: %v changed %v", err, r.Changed)
	}
}

// reboot true asks the agent for a restart only when updates were installed and need one, and
// never in a check-only run or one that failed.
func TestReboot(t *testing.T) {
	needs := func([]string, bool) applied {
		return applied{RebootRequired: true, Updates: []outcome{{ID: "u1", Downloaded: true, Installed: true}, {ID: "u3", Downloaded: true, Installed: true}}}
	}
	partly := func([]string, bool) applied {
		return applied{RebootRequired: true, Updates: []outcome{{ID: "u1", Downloaded: true, Installed: true}, {ID: "u3", HResult: 1}}}
	}
	const line = "##mz[task.restart delay=0;postDelay=0]Restart after Windows updates\n"
	for _, tc := range []struct {
		name      string
		in        map[string]string
		result    func([]string, bool) applied
		checkOnly bool
		restart   bool
		out       string
	}{
		{"installed and needed", map[string]string{"reboot": "true"}, needs, false, true, "the agent restarts the machine after this job ends"},
		{"reboot false", map[string]string{"reboot": "false"}, needs, false, false, "does not restart"},
		{"reboot unset", nil, needs, false, false, "does not restart"},
		{"not needed", map[string]string{"reboot": "true"}, nil, false, false, ""},
		{"downloaded only", map[string]string{"reboot": "true", "state": "downloaded"}, needs, false, false, ""},
		{"checkOnly", map[string]string{"reboot": "true"}, needs, true, false, "Would restart the machine"},
		{"an update failed", map[string]string{"reboot": "true"}, partly, false, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			setInputs(t, tc.in)
			run(&task.Run{CheckOnly: tc.checkOnly}, &fake{found: offer(), result: tc.result})
			if got := strings.Count(out.String(), "##mz[task.restart"); got != map[bool]int{true: 1}[tc.restart] ||
				tc.restart && !strings.Contains(out.String(), line) || !strings.Contains(out.String(), tc.out) {
				t.Fatalf("%d restart lines, output:\n%s", got, out.String())
			}
		})
	}
}

func TestLogPath(t *testing.T) {
	task.Out = &bytes.Buffer{}
	path := filepath.Join(t.TempDir(), "updates.log")
	setInputs(t, map[string]string{"logPath": path})
	if err := run(&task.Run{CheckOnly: true}, &fake{found: offer()}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("checkOnly wrote the log: %v", err)
	}
	for range 2 {
		if err := run(&task.Run{}, &fake{found: offer()}); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), "Searching for updates"); n != 2 || !strings.Contains(string(b), "Installed: 2026-12 Cumulative") || !strings.Contains(string(b), "\r\n") {
		t.Errorf("log file:\n%s", b)
	}
}
