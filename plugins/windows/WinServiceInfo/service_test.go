// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake is a service manager holding services; it records every call.
type fake struct {
	services map[string]raw
	listErr  error
	readErr  map[string]error
	calls    []string
}

func newFake() *fake {
	return &fake{services: map[string]raw{
		"Spooler": {Name: "Spooler", DisplayName: "Print Spooler", ServiceType: 0x110, StartType: 2, State: 4, ControlsAccepted: 0x105,
			ProcessID: 4242, Flags: 1, Dependencies: []string{"RPCSS", "http"}, SidType: 1,
			FailureActions: []rawAction{{1, 60000}, {3, 0}}, FailureResetPeriodSec: 86400, FailureCommand: `C:\fix.cmd`,
			Triggers: []rawTrigger{{20, 1, "{01234567-89ab-cdef-0123-456789abcdef}"}}},
		"WinRM":    {Name: "WinRM", DisplayName: "Windows Remote Management (WS-Management)", StartType: 2, DelayedAutoStart: true, State: 1, ServiceType: 0x20},
		"Winmgmt":  {Name: "Winmgmt", DisplayName: "Windows Management Instrumentation", StartType: 2, State: 4, ServiceType: 0x20},
		"disk":     {Name: "disk", DisplayName: "Disk Driver", StartType: 0, State: 4, ServiceType: 0x1, ErrorControl: 3},
		"CDPUser_": {Name: "CDPUser_", DisplayName: "Connected Devices User", StartType: 2, State: 4, ServiceType: 0xe0, LaunchProtection: 9},
	}}
}

func (f *fake) List() ([]entry, error) {
	f.calls = append(f.calls, "List")
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []entry
	for _, r := range f.services {
		out = append(out, entry{r.Name, r.DisplayName})
	}
	return out, nil
}

func (f *fake) Read(name string) (raw, error) {
	f.calls = append(f.calls, "Read "+name)
	if err := f.readErr[name]; err != nil {
		return raw{}, err
	}
	return f.services[name], nil
}

var unescape = strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")

// runWith runs the task with inputs and returns its outputs, its log and the result file's services.
func runWith(t *testing.T, f *fake, inputs map[string]string) (map[string]string, string, []info, error) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	for k, v := range inputs {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
	var out bytes.Buffer
	old := task.Out
	task.Out = &out
	defer func() { task.Out = old }()
	err := run(f)
	outs := map[string]string{}
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[k] = unescape.Replace(v)
		}
	}
	var res struct {
		Exists   bool   `json:"exists"`
		Services []info `json:"services"`
	}
	if p := outs["resultFile"]; p != "" {
		b, rerr := os.ReadFile(p)
		if rerr != nil || json.Unmarshal(b, &res) != nil {
			t.Fatalf("result file %s: %v", p, rerr)
		}
		if res.Exists != (len(res.Services) > 0) {
			t.Fatalf("exists %v with %d services", res.Exists, len(res.Services))
		}
	}
	return outs, out.String(), res.Services, err
}

func names(s []info) string {
	var n []string
	for _, i := range s {
		n = append(n, i.Name)
	}
	return strings.Join(n, ",")
}

func TestMatch(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"", "CDPUser_,disk,Spooler,Winmgmt,WinRM"},
		{"spooler", "Spooler"},
		{"Print Spooler", "Spooler"},
		{"print spooler", "Spooler"},
		{"Win*", "Winmgmt,WinRM"},
		{"win??", "WinRM"},
		{"*", "CDPUser_,disk,Spooler,Winmgmt,WinRM"},
		{"Print*", ""},     // a wildcard matches key names only
		{"Spool", ""},      // a name without a wildcard matches whole
		{"[Ss]pooler", ""}, // brackets are literal
		{"Spooler;echo INJECTED", ""},
		{"$(Write-Output INJECTED)", ""},
		{"-Spooler", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			outs, _, svcs, err := runWith(t, f, map[string]string{"name": tc.name})
			if err != nil {
				t.Fatal(err)
			}
			if got := names(svcs); got != tc.want {
				t.Fatalf("services %q, want %q", got, tc.want)
			}
			wantExists := map[bool]string{true: "true", false: "false"}[tc.want != ""]
			if outs["exists"] != wantExists || outs["count"] != itoa(len(svcs)) || outs["json"] == "" {
				t.Fatalf("outputs %v", outs)
			}
			if _, ok := outs["changed"]; ok {
				t.Fatal("run itself sets no changed; infoout.Main does")
			}
		})
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestConvert(t *testing.T) {
	f := newFake()
	_, _, svcs, err := runWith(t, f, map[string]string{"name": "Spooler"})
	if err != nil || len(svcs) != 1 {
		t.Fatal(svcs, err)
	}
	s := svcs[0]
	if s.State != "started" || s.StartMode != "auto" || s.ServiceType != "win32_own_process" || !s.DesktopInteract ||
		s.ErrorControl != "ignore" || s.SidInfo != "unrestricted" || s.LaunchProtection != "none" || s.ProcessID != 4242 {
		t.Fatalf("%+v", s)
	}
	if strings.Join(s.ControlsAccepted, ",") != "stop,shutdown,pre_shutdown" || strings.Join(s.ServiceFlags, ",") != "runs_in_system_process" {
		t.Fatalf("controls %v flags %v", s.ControlsAccepted, s.ServiceFlags)
	}
	if len(s.FailureActions) != 2 || s.FailureActions[0] != (action{"restart", 60000}) || s.FailureActions[1].Type != "run_command" {
		t.Fatalf("failure actions %v", s.FailureActions)
	}
	if len(s.Triggers) != 1 || s.Triggers[0] != (trigger{"custom", "start_service", "{01234567-89ab-cdef-0123-456789abcdef}"}) {
		t.Fatalf("triggers %v", s.Triggers)
	}
	if s.DependencyOf == nil || s.RequiredPrivileges == nil {
		t.Fatal("an empty list must be [] in the JSON")
	}

	_, _, svcs, _ = runWith(t, newFake(), map[string]string{"name": "WinRM"})
	if svcs[0].StartMode != "delayed" || svcs[0].State != "stopped" || svcs[0].ServiceType != "win32_share_process" {
		t.Fatalf("%+v", svcs[0])
	}
	_, _, svcs, _ = runWith(t, newFake(), map[string]string{"name": "disk"})
	if svcs[0].StartMode != "boot" || svcs[0].ServiceType != "kernel_driver" || svcs[0].ErrorControl != "critical" {
		t.Fatalf("%+v", svcs[0])
	}
	// A per-user service instance (0x80 flag) and codes newer than the task keep a hex name.
	_, _, svcs, _ = runWith(t, newFake(), map[string]string{"name": "CDPUser_"})
	if svcs[0].ServiceType != "user_share_service" || svcs[0].LaunchProtection != "0x9" {
		t.Fatalf("%+v", svcs[0])
	}
}

func TestReadErrors(t *testing.T) {
	f := newFake()
	f.readErr = map[string]error{"WinRM": errNoService, "Winmgmt": errors.New("Access is denied.")}
	_, log, svcs, err := runWith(t, f, map[string]string{"name": "Win*"})
	if err != nil || len(svcs) != 0 {
		t.Fatal(svcs, err)
	}
	if !strings.Contains(log, "The service Winmgmt is left out: Access is denied.") || strings.Contains(log, "WinRM is left out") {
		t.Fatalf("log %q", log)
	}

	f = newFake()
	f.listErr = errors.New("open the service manager: Access is denied.")
	outs, _, _, err := runWith(t, f, nil)
	if err == nil || len(outs) != 0 {
		t.Fatalf("list error: %v, outputs %v", err, outs)
	}
}

func TestNoTemp(t *testing.T) {
	t.Setenv("MZ_TEMP", "")
	task.Out = &bytes.Buffer{}
	if err := run(newFake()); err == nil || !strings.Contains(err.Error(), "MZ_TEMP") {
		t.Fatal(err)
	}
}
