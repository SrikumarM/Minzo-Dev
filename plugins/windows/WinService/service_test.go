// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

// fake is one service, or none when exists is false; Set copies the wanted settings, as a real write would.
type fake struct {
	exists      bool
	state, mode string
	cfg         config
	calls       []string
	timeout     time.Duration
}

func (f *fake) Status() (string, string, error) { return f.state, f.mode, nil }
func (f *fake) Config() (config, error)         { return f.cfg, nil }
func (f *fake) SetStartMode(m string) error {
	f.calls, f.mode = append(f.calls, "mode "+m), m
	return nil
}
func (f *fake) Set(setting string, c config, password string) error {
	if password != "" {
		setting += " pw"
	}
	f.calls, f.cfg = append(f.calls, "set "+setting), c
	return nil
}
func (f *fake) Start() error { f.calls, f.state = append(f.calls, "start"), "running"; return nil }
func (f *fake) Stop(dependents bool) error {
	f.calls, f.state = append(f.calls, map[bool]string{false: "stop", true: "stop+deps"}[dependents]), "stopped"
	return nil
}
func (f *fake) Pause() error { f.calls, f.state = append(f.calls, "pause"), "paused"; return nil }
func (f *fake) Continue() error {
	f.calls, f.state = append(f.calls, "continue"), "running"
	return nil
}
func (f *fake) Delete() error { f.calls, f.exists = append(f.calls, "delete"), false; return nil }
func (f *fake) Close()        {}

func (f *fake) open(_ string, timeout time.Duration, _ bool) (service, error) {
	if !f.exists {
		return nil, errNoService
	}
	f.timeout = timeout
	return f, nil
}

// create keeps what Windows takes at creation and the defaults of the rest.
func (f *fake) create(name string, c config, startMode, password string) error {
	call := "create " + startMode
	if password != "" {
		call += " pw"
	}
	f.calls, f.exists, f.state, f.mode = append(f.calls, call), true, "stopped", strings.Replace(startMode, "delayed", "auto", 1)
	d := newConfig(name, c.Path)
	d.DisplayName, d.Username, d.ServiceType, d.ErrorControl, d.LoadOrderGroup, d.Dependencies, d.DesktopInteract =
		c.DisplayName, c.Username, c.ServiceType, c.ErrorControl, c.LoadOrderGroup, c.Dependencies, c.DesktopInteract
	f.cfg = d
	return nil
}

func spooler() *fake {
	return &fake{exists: true, state: "running", mode: "auto", cfg: config{DisplayName: "Print Spooler", Path: `C:\Windows\System32\spoolsv.exe`,
		Username: "LocalSystem", ServiceType: "win32_own_process", ErrorControl: "normal", SidInfo: "none", Dependencies: []string{"RPCSS", "http"},
		FailureActions: []action{{"restart", 60000}}, FailureResetPeriodSec: 86400}}
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

func runFake(f *fake, checkOnly bool) (*task.Run, error) {
	r := &task.Run{CheckOnly: checkOnly}
	return r, run(r, f.open, f.create)
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, state, mode string
		inputs            map[string]string
		calls             string
	}{
		{"start a stopped service", "stopped", "manual", map[string]string{"state": "started"}, "start"},
		{"started is kept", "running", "auto", map[string]string{"state": "started", "startMode": "auto"}, ""},
		{"continue a paused service", "paused", "auto", map[string]string{"state": "started"}, "continue"},
		{"stop", "running", "auto", map[string]string{"state": "stopped"}, "stop"},
		{"stop with dependents", "running", "auto", map[string]string{"state": "stopped", "forceDependentServices": "true"}, "stop+deps"},
		{"stop a paused service", "paused", "auto", map[string]string{"state": "stopped"}, "stop"},
		{"stopped is kept", "stopped", "auto", map[string]string{"state": "stopped"}, ""},
		{"pause", "running", "auto", map[string]string{"state": "paused"}, "pause"},
		{"pause a stopped service starts it first", "stopped", "auto", map[string]string{"state": "paused"}, "start|pause"},
		{"paused is kept", "paused", "auto", map[string]string{"state": "paused"}, ""},
		{"start mode before state", "running", "auto", map[string]string{"state": "stopped", "startMode": "disabled"}, "mode disabled|stop"},
		{"auto to delayed", "running", "auto", map[string]string{"startMode": "delayed"}, "mode delayed"},
		{"display name and description", "running", "auto", map[string]string{"displayName": "Spooler 2", "description": "Prints"}, "set displayName|set description"},
		{"same display name", "running", "auto", map[string]string{"displayName": "Print Spooler", "path": `c:\windows\system32\SPOOLSV.EXE`}, ""},
		{"path", "running", "auto", map[string]string{"path": `"C:\Program Files\App\app.exe" -service`}, "set path"},
		{"set dependencies in another order and case", "running", "auto", map[string]string{"dependencies": "HTTP\nrpcss"}, ""},
		{"add a dependency", "running", "auto", map[string]string{"dependencies": "rpcss, Tcpip", "dependencyAction": "add"}, "set dependencies"},
		{"remove every dependency", "running", "auto", map[string]string{"dependencies": "rpcss, http", "dependencyAction": "remove"}, "set dependencies"},
		{"remove a missing dependency", "running", "auto", map[string]string{"dependencies": "Tcpip", "dependencyAction": "remove"}, ""},
		{"set dependencies", "running", "auto", map[string]string{"dependencies": "Tcpip"}, "set dependencies"},
		{"settings", "running", "auto", map[string]string{"errorControl": "severe", "loadOrderGroup": "Base", "sidInfo": "unrestricted",
			"requiredPrivileges": "SeChangeNotifyPrivilege\nSeImpersonatePrivilege", "preShutdownTimeoutMs": "30000", "serviceType": "win32_share_process"},
			"set serviceType|set errorControl|set loadOrderGroup|set sidInfo|set requiredPrivileges|set preShutdownTimeoutMs"},
		{"failure actions", "running", "auto", map[string]string{"failureActions": "restart 1000\nrun_command 5000, reboot", "failureCommand": `C:\tools\alert.exe`,
			"failureRebootMsg": "Rebooting", "failureActionsOnNonCrashFailure": "true"},
			"set failureActions|set failureCommand|set failureRebootMsg|set failureActionsOnNonCrashFailure"},
		{"reset period alone keeps the actions", "running", "auto", map[string]string{"failureResetPeriodSec": "0"}, "set failureActions"},
		{"same failure actions", "running", "auto", map[string]string{"failureActions": "RESTART 60000", "failureResetPeriodSec": "86400"}, ""},
		{"run as an account", "running", "auto", map[string]string{"username": `CORP\svc-app`, "password": "S3cret;$(x)"}, "set username pw"},
		{"a bare name is a local account", "running", "auto", map[string]string{"username": "builder", "password": "pw"}, "set username pw"},
		{"same account, password on create only", "running", "auto", map[string]string{"username": "localsystem", "password": "ignored"}, ""},
		{"built-in account without a password", "running", "auto", map[string]string{"username": "NT AUTHORITY\\Network Service"}, "set username"},
		{"managed account without a password", "running", "auto", map[string]string{"username": `CORP\gmsa-app$`}, "set username"},
		{"interactive: the account goes first", "running", "auto", map[string]string{"desktopInteract": "true"}, "set desktopInteract"},
		{"absent stops and deletes", "running", "auto", map[string]string{"state": "absent", "forceDependentServices": "true"}, "stop+deps|delete"},
		{"absent stopped", "stopped", "auto", map[string]string{"state": "absent"}, "delete"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, map[string]string{"name": "Spooler"})
			setInputs(t, tt.inputs)
			for _, checkOnly := range []bool{true, false} {
				f := spooler()
				f.state, f.mode = tt.state, tt.mode
				r, err := runFake(f, checkOnly)
				if err != nil {
					t.Fatal(err)
				}
				want := tt.calls
				if checkOnly {
					want = ""
				}
				if got := strings.Join(f.calls, "|"); got != want || r.Changed != (tt.calls != "") || f.timeout != time.Minute {
					t.Fatalf("checkOnly %v: calls %q changed %v timeout %s, want %q %v 1m", checkOnly, got, r.Changed, f.timeout, want, tt.calls != "")
				}
				if checkOnly {
					continue
				}
				// The second run finds everything in place.
				f.calls = nil
				if r, err = runFake(f, false); err != nil || r.Changed || len(f.calls) > 0 {
					t.Errorf("second run: err %v changed %v calls %q", err, r.Changed, f.calls)
				}
			}
		})
	}
}

func TestRestartAlwaysChanges(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"name": "Spooler", "state": "restarted"})
	for state, want := range map[string]string{"running": "stop|start", "stopped": "start"} {
		f := spooler()
		f.state = state
		r, err := runFake(f, false)
		if err != nil || !r.Changed || strings.Join(f.calls, "|") != want {
			t.Errorf("%s: err %v changed %v calls %q, want %q", state, err, r.Changed, f.calls, want)
		}
	}
}

func TestPasswordAlways(t *testing.T) {
	var log bytes.Buffer
	task.Out = &log
	setInputs(t, map[string]string{"name": "Spooler", "username": `.\builder`, "password": "Pa;ss]w%rd", "updatePassword": "always"})
	f := spooler()
	f.cfg.Username = `.\builder`
	for range 2 {
		f.calls = nil
		if r, err := runFake(f, false); err != nil || !r.Changed || strings.Join(f.calls, "|") != "set username pw" {
			t.Fatalf("err %v changed %v calls %q", err, r.Changed, f.calls)
		}
	}
	// The password appears in the setsecret commands only.
	if strings.Count(log.String(), task.Escape("Pa;ss]w%rd")) != 2 || !strings.HasPrefix(log.String(), "##mz[task.setsecret]") {
		t.Errorf("log %q", log.String())
	}
	// A service created in this run got the password at creation, so it is not set a second time.
	setInputs(t, map[string]string{"name": "MinzoTestSvc", "path": `C:\minzo-plugin-test\svc.exe`})
	f = &fake{}
	if _, err := runFake(f, false); err != nil || strings.Join(f.calls, "|") != "create manual pw" {
		t.Errorf("err %v calls %q", err, f.calls)
	}
}

func TestCreate(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name   string
		inputs map[string]string
		calls  string
	}{
		{"path only", map[string]string{}, "create manual"},
		{"started", map[string]string{"state": "started", "startMode": "auto"}, "create auto|start"},
		{"delayed, described, as an account", map[string]string{"startMode": "delayed", "description": "Test", "username": "builder", "password": "pw",
			"failureActions": "restart 1000"},
			"create delayed pw|set description|set failureActions|mode delayed"},
		{"absent and missing", map[string]string{"state": "absent"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, map[string]string{"name": "MinzoTestSvc", "path": `"C:\minzo-plugin-test\svc.exe" run`})
			setInputs(t, tt.inputs)
			for _, checkOnly := range []bool{true, false} {
				f := &fake{}
				r, err := runFake(f, checkOnly)
				want := tt.calls
				if checkOnly {
					want = ""
				}
				if got := strings.Join(f.calls, "|"); err != nil || got != want || r.Changed != (tt.calls != "") {
					t.Fatalf("checkOnly %v: err %v calls %q changed %v, want %q", checkOnly, err, got, r.Changed, want)
				}
				if checkOnly {
					continue
				}
				f.calls = nil
				if r, err = runFake(f, false); err != nil || r.Changed || len(f.calls) > 0 {
					t.Errorf("second run: err %v changed %v calls %q", err, r.Changed, f.calls)
				}
			}
		})
	}
}

// TestRunErrors covers the errors that need the service's current settings.
func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	for _, tt := range []struct {
		inputs map[string]string
		want   string
	}{
		{map[string]string{"state": "started"}, "does not exist on this machine; give the input path"},
		{map[string]string{"path": `C:\x.exe`, "username": "builder"}, "the input password is required"},
		{map[string]string{"path": `C:\x.exe`, "desktopInteract": "true", "username": "NT AUTHORITY\\LocalService"}, "the input desktopInteract"},
		{map[string]string{"path": `C:\x.exe`, "desktopInteract": "true", "serviceType": "user_own_service"}, "the input desktopInteract"},
		{map[string]string{"path": `C:\x.exe`, "failureResetPeriodSec": "60"}, "the input failureResetPeriodSec needs failureActions"},
		{map[string]string{"path": `C:\x.exe`, "failureActions": "run_command"}, "needs failureCommand"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			setInputs(t, map[string]string{"name": "MinzoTestSvc"})
			setInputs(t, tt.inputs)
			f := &fake{}
			r, err := runFake(f, false)
			if err == nil || !strings.Contains(err.Error(), tt.want) || len(f.calls) > 0 || r.Changed {
				t.Errorf("err %v calls %q, want %q and no change", err, f.calls, tt.want)
			}
		})
	}
	// On an existing service: another account without a password.
	setInputs(t, map[string]string{"name": "Spooler", "username": `CORP\app`})
	f := spooler()
	if _, err := runFake(f, false); err == nil || !strings.Contains(err.Error(), "the input password is required") || len(f.calls) > 0 {
		t.Errorf("err %v calls %q", err, f.calls)
	}
}
