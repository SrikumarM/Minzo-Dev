// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// unit is one unit the fake manager knows.
type unit struct{ load, active, sub, file string }

// fake is a systemctl that keeps unit state, so a second run sees the first run's changes.
// It records every call that is not a read.
type fake struct {
	units map[string]*unit
	calls []string
	fail  string // a verb that fails
}

func newFake(name string, u unit) *fake { return &fake{units: map[string]*unit{name: &u}} }

func (f *fake) run(args ...string) (result, error) {
	verb, name := "", args[len(args)-1]
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			verb = a
			break
		}
	}
	u := f.units[name]
	if verb != "show" && verb != "is-enabled" {
		f.calls = append(f.calls, strings.Join(args, " "))
	}
	if verb == f.fail {
		return result{Err: "Job failed\n", Code: 1}, nil
	}
	switch verb {
	case "show":
		if u == nil {
			return result{Out: "Id=" + name + "\nLoadState=not-found\nActiveState=inactive\nSubState=dead\nUnitFileState=\n"}, nil
		}
		return result{Out: "Id=" + name + "\nLoadState=" + u.load + "\nActiveState=" + u.active + "\nSubState=" + u.sub +
			"\nUnitFileState=" + u.file + "\nMainPID=" + map[bool]string{true: "42", false: "0"}[u.active == "active"] +
			"\nExecStart={ path=/bin/x ; argv[]=/bin/x --token t0ken-arg ; ignore_errors=no ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }" +
			"\nExecStartPreEx={ path=/bin/pre ; argv[]=/bin/pre pre-s3cret ; flags= ; start_time=[n/a] } { path=/bin/pre2 ; argv[]=/bin/pre2 ; flags=ignore-failure }" +
			"\nExecMainPID=42\nEnvironment=DB_PASSWORD=s3cret\n"}, nil
	case "is-enabled":
		if u == nil {
			return result{Err: "Failed to get unit file state for " + name + ": No such file or directory\n", Code: 1}, nil
		}
		code := 0
		if !onStates[u.file] {
			code = 1
		}
		return result{Out: u.file + "\n", Code: code}, nil
	case "daemon-reload", "daemon-reexec":
		return result{}, nil
	}
	switch verb {
	case "mask":
		if u == nil {
			u = &unit{active: "inactive", sub: "dead"}
			f.units[name] = u
		}
		u.load, u.file = "masked", "masked"
		if strings.Contains(strings.Join(args, " "), "--runtime") {
			u.file = "masked-runtime"
		}
	case "unmask":
		u.load, u.file = "loaded", "disabled"
	case "enable":
		u.file = "enabled"
	case "disable":
		u.file = "disabled"
	case "start", "restart", "reload":
		u.active, u.sub = "active", "running"
	case "stop":
		u.active, u.sub = "inactive", "dead"
	}
	return result{}, nil
}

func setInputs(t *testing.T, in map[string]string) {
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name      string
		u         unit
		in        map[string]string
		checkOnly bool
		root      bool
		calls     string
		changed   bool
	}{
		{"start a stopped unit", unit{"loaded", "inactive", "dead", "enabled"}, map[string]string{"STATE": "started"}, false, true, "start -- web", true},
		{"started is kept", unit{"loaded", "active", "running", "enabled"}, map[string]string{"STATE": "started"}, false, true, "", false},
		{"activating counts as started", unit{"loaded", "activating", "start", "enabled"}, map[string]string{"STATE": "started"}, false, true, "", false},
		{"checkOnly changes nothing", unit{"loaded", "inactive", "dead", "disabled"}, map[string]string{"STATE": "started", "ENABLED": "true"}, true, false, "", true},
		{"checkOnly kept is no change", unit{"loaded", "active", "running", "enabled"}, map[string]string{"STATE": "started", "ENABLED": "true"}, true, false, "", false},
		{"stop a running unit", unit{"loaded", "active", "running", "enabled"}, map[string]string{"STATE": "stopped"}, false, true, "stop -- web", true},
		{"stopped is kept", unit{"loaded", "failed", "failed", "enabled"}, map[string]string{"STATE": "stopped"}, false, true, "", false},
		{"restart always", unit{"loaded", "active", "running", "enabled"}, map[string]string{"STATE": "restarted"}, false, true, "restart -- web", true},
		{"reload a running unit", unit{"loaded", "active", "running", "enabled"}, map[string]string{"STATE": "reloaded"}, false, true, "reload -- web", true},
		{"reload starts a stopped unit", unit{"loaded", "inactive", "dead", "enabled"}, map[string]string{"STATE": "reloaded"}, false, true, "start -- web", true},
		{"no block", unit{"loaded", "inactive", "dead", "enabled"}, map[string]string{"STATE": "started", "NOBLOCK": "true"}, false, true, "--no-block start -- web", true},
		{"enable", unit{"loaded", "active", "running", "disabled"}, map[string]string{"ENABLED": "true"}, false, true, "enable -- web", true},
		{"enable with force", unit{"loaded", "active", "running", "disabled"}, map[string]string{"ENABLED": "true", "FORCE": "true"}, false, true, "--force enable -- web", true},
		{"enabled is kept", unit{"loaded", "active", "running", "enabled"}, map[string]string{"ENABLED": "true"}, false, true, "", false},
		{"static counts as enabled", unit{"loaded", "active", "running", "static"}, map[string]string{"ENABLED": "true"}, false, true, "", false},
		{"disable", unit{"loaded", "active", "running", "enabled"}, map[string]string{"ENABLED": "false"}, false, true, "disable -- web", true},
		{"disable a runtime enable", unit{"loaded", "active", "running", "enabled-runtime"}, map[string]string{"ENABLED": "false"}, false, true, "disable --runtime -- web", true},
		{"disabled is kept", unit{"loaded", "active", "running", "disabled"}, map[string]string{"ENABLED": "false"}, false, true, "", false},
		{"mask", unit{"loaded", "inactive", "dead", "disabled"}, map[string]string{"MASKED": "true"}, false, true, "mask -- web", true},
		{"mask with force", unit{"loaded", "inactive", "dead", "disabled"}, map[string]string{"MASKED": "true", "FORCE": "true"}, false, true, "--force mask -- web", true},
		{"masked is kept", unit{"masked", "inactive", "dead", "masked"}, map[string]string{"MASKED": "true"}, false, true, "", false},
		{"mask and stop", unit{"loaded", "active", "running", "enabled"}, map[string]string{"MASKED": "true", "STATE": "stopped"}, false, true, "mask -- web|stop -- web", true},
		{"disable then mask", unit{"loaded", "active", "running", "enabled"}, map[string]string{"MASKED": "true", "ENABLED": "false"}, false, true, "disable -- web|mask -- web", true},
		{"unmask", unit{"masked", "inactive", "dead", "masked"}, map[string]string{"MASKED": "false"}, false, true, "unmask -- web", true},
		{"unmask a runtime mask", unit{"masked", "inactive", "dead", "masked-runtime"}, map[string]string{"MASKED": "false"}, false, true, "unmask --runtime -- web", true},
		{"unmasked is kept", unit{"loaded", "inactive", "dead", "disabled"}, map[string]string{"MASKED": "false"}, false, true, "", false},
		{"unmask, enable and start", unit{"masked", "inactive", "dead", "masked"}, map[string]string{"MASKED": "false", "ENABLED": "true", "STATE": "started"}, false, true, "unmask -- web|enable -- web|start -- web", true},
		{"checkOnly unmask and enable", unit{"masked", "inactive", "dead", "masked"}, map[string]string{"MASKED": "false", "ENABLED": "true"}, true, false, "", true},
		{"masked unit can be stopped", unit{"masked", "inactive", "dead", "masked"}, map[string]string{"STATE": "stopped"}, false, true, "", false},
		{"mask a unit that does not exist", unit{}, map[string]string{"NAME": "ghost", "MASKED": "true"}, false, true, "mask -- ghost", true},
		{"unmask a unit that does not exist", unit{}, map[string]string{"NAME": "ghost", "MASKED": "false"}, false, true, "", false},
		{"daemon reload first, not a change", unit{"loaded", "active", "running", "enabled"}, map[string]string{"DAEMONRELOAD": "true", "STATE": "started"}, false, true, "daemon-reload", false},
		{"daemon reload and reexec alone", unit{}, map[string]string{"NAME": "", "DAEMONRELOAD": "true", "DAEMONREEXEC": "true"}, false, true, "daemon-reload|daemon-reexec", false},
		{"daemon reload in checkOnly", unit{}, map[string]string{"NAME": "", "DAEMONRELOAD": "true"}, true, false, "", false},
		{"user scope", unit{"loaded", "inactive", "dead", "disabled"}, map[string]string{"SCOPE": "user", "ENABLED": "true", "STATE": "started", "DAEMONRELOAD": "true"}, false, false, "--user daemon-reload|--user enable -- web|--user start -- web", true},
		{"global enable", unit{"loaded", "", "", "disabled"}, map[string]string{"SCOPE": "global", "ENABLED": "true"}, false, true, "--global enable -- web", true},
		{"global enabled kept", unit{"loaded", "", "", "enabled"}, map[string]string{"SCOPE": "global", "ENABLED": "true"}, false, true, "", false},
		{"global mask", unit{"loaded", "", "", "enabled"}, map[string]string{"SCOPE": "global", "MASKED": "true"}, false, true, "--global mask -- web", true},
		{"global unmask", unit{"masked", "", "", "masked"}, map[string]string{"SCOPE": "global", "MASKED": "false"}, false, true, "--global unmask -- web", true},
		{"system scope by name", unit{"loaded", "inactive", "dead", "enabled"}, map[string]string{"SCOPE": "SYSTEM", "STATE": "started"}, false, true, "start -- web", true},
		{"enable then start", unit{"loaded", "inactive", "dead", "disabled"}, map[string]string{"STATE": "started", "ENABLED": "true"}, false, true, "enable -- web|start -- web", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "web")
			setInputs(t, tt.in)
			unitName := task.Input("name")
			f := &fake{units: map[string]*unit{}}
			if tt.u.load != "" {
				u := tt.u
				f.units[unitName] = &u
			}
			s := &system{run: f.run, isRoot: tt.root}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, s); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
			if tt.checkOnly {
				return
			}
			// A second identical run changes nothing (restart and reload always change).
			if st := task.Input("state"); st == "restarted" || st == "reloaded" {
				return
			}
			f.calls = nil
			r = &task.Run{}
			if err := run(r, s); err != nil {
				t.Fatal(err)
			}
			for _, c := range f.calls {
				if !strings.Contains(c, "daemon-re") {
					t.Errorf("second run called %q", c)
				}
			}
			if r.Changed {
				t.Error("second run changed")
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name string
		u    unit
		in   map[string]string
		root bool
		want string
	}{
		{"missing unit", unit{}, map[string]string{"STATE": "started"}, true, "does not exist"},
		{"missing unit enable", unit{}, map[string]string{"ENABLED": "false"}, true, "does not exist"},
		{"static cannot be disabled", unit{"loaded", "active", "running", "static"}, map[string]string{"ENABLED": "false"}, true, "cannot change"},
		{"generated cannot be enabled either way", unit{"loaded", "active", "running", "generated"}, map[string]string{"ENABLED": "false"}, true, "cannot change"},
		{"masked cannot be enabled", unit{"masked", "inactive", "dead", "masked"}, map[string]string{"ENABLED": "true"}, true, "masked"},
		{"masked cannot be started", unit{"masked", "inactive", "dead", "masked"}, map[string]string{"STATE": "started"}, true, "masked"},
		{"not root", unit{"loaded", "inactive", "dead", "enabled"}, map[string]string{"STATE": "started"}, false, "needs root"},
		{"not root global", unit{"loaded", "", "", "disabled"}, map[string]string{"SCOPE": "global", "ENABLED": "true"}, false, "needs root"},
		{"not root daemon reload", unit{"loaded", "inactive", "dead", "enabled"}, map[string]string{"DAEMONRELOAD": "true"}, false, "needs root"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "web")
			setInputs(t, tt.in)
			f := &fake{units: map[string]*unit{}}
			if tt.u.load != "" {
				u := tt.u
				f.units["web"] = &u
			}
			r := &task.Run{}
			err := run(r, &system{run: f.run, isRoot: tt.root})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err %v, want %q", err, tt.want)
			}
			// No failure here changed anything, so none reports a change (the root check runs before r.Change).
			if len(f.calls) != 0 || r.Changed {
				t.Errorf("calls %q, changed %v", f.calls, r.Changed)
			}
		})
	}
}

func TestSystemctlFails(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "web")
	t.Setenv("INPUT_STATE", "started")
	f := newFake("web", unit{"loaded", "inactive", "dead", "enabled"})
	f.fail = "start"
	err := run(&task.Run{}, &system{run: f.run, isRoot: true})
	if err == nil || !strings.Contains(err.Error(), "Job failed") || !strings.Contains(err.Error(), "exit 1") {
		t.Errorf("err %v", err)
	}
}

func TestRunnerError(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "web")
	t.Setenv("INPUT_STATE", "started")
	boom := errors.New("systemctl is not on PATH")
	if err := run(&task.Run{}, &system{run: func(...string) (result, error) { return result{}, boom }, isRoot: true}); !errors.Is(err, boom) {
		t.Errorf("err %v", err)
	}
}

func TestShowFails(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "web")
	t.Setenv("INPUT_STATE", "started")
	t.Setenv("INPUT_SCOPE", "user")
	fail := func(...string) (result, error) {
		return result{Err: "Failed to connect to bus: No medium found\n", Code: 1}, nil
	}
	if err := run(&task.Run{}, &system{run: fail}); err == nil || !strings.Contains(err.Error(), "connect to bus") {
		t.Errorf("err %v", err)
	}
}

func TestGlobalIsEnabledFails(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "web")
	t.Setenv("INPUT_ENABLED", "true")
	t.Setenv("INPUT_SCOPE", "global")
	fail := func(...string) (result, error) { return result{Err: "Access denied\n", Code: 4}, nil }
	if err := run(&task.Run{}, &system{run: fail, isRoot: true}); err == nil || !strings.Contains(err.Error(), "Access denied") {
		t.Errorf("err %v", err)
	}
}

// The outputs show the state after the change, and the whole property list goes to resultFile.
func TestOutputs(t *testing.T) {
	var out strings.Builder
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	tmp := t.TempDir()
	t.Setenv("MZ_TEMP", tmp)
	t.Setenv("INPUT_NAME", "web")
	t.Setenv("INPUT_STATE", "started")
	f := newFake("web", unit{"loaded", "inactive", "dead", "enabled"})
	if err := run(&task.Run{}, &system{run: f.run, isRoot: true}); err != nil {
		t.Fatal(err)
	}
	log := out.String()
	for _, want := range []string{"variable=activeState;isOutput=true]active\n", "variable=subState;isOutput=true]running\n",
		"variable=mainPID;isOutput=true]42\n", "variable=unitFileState;isOutput=true]enabled\n", "variable=loadState;isOutput=true]loaded\n",
		"variable=resultFile;isOutput=true]", "variable=json;isOutput=true]"} {
		if !strings.Contains(log, want) {
			t.Errorf("no %q in\n%s", want, log)
		}
	}
	files, _ := filepath.Glob(filepath.Join(tmp, "systemd-web-*.json"))
	if len(files) != 1 {
		t.Fatalf("result files %v", files)
	}
	b, _ := os.ReadFile(files[0])
	var props map[string]string
	if err := json.Unmarshal(b, &props); err != nil || props["ExecStart"] != "/bin/x" || props["ExecStartPreEx"] != "/bin/pre ; /bin/pre2" || props["ExecMainPID"] != "42" || props["ActiveState"] != "active" {
		t.Errorf("props %v err %v", props, err)
	}
	if _, ok := props["Environment"]; ok || strings.Contains(log, "s3cret") {
		t.Errorf("the unit's Environment reached the outputs: %v\n%s", props, log)
	}
	// Command arguments may hold secrets too: only the program paths reach the outputs.
	if s := string(b) + log; strings.Contains(s, "t0ken-arg") || strings.Contains(s, "pre-s3cret") {
		t.Errorf("command arguments reached the outputs: %v\n%s", props, log)
	}
}

// Without MZ_TEMP the scalar outputs are still set.
func TestOutputsWithoutTemp(t *testing.T) {
	var out strings.Builder
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	t.Setenv("MZ_TEMP", "")
	t.Setenv("INPUT_NAME", "web")
	t.Setenv("INPUT_ENABLED", "true")
	f := newFake("web", unit{"loaded", "active", "running", "enabled"})
	if err := run(&task.Run{}, &system{run: f.run}); err != nil {
		t.Fatal(err)
	}
	if log := out.String(); !strings.Contains(log, "variable=activeState;isOutput=true]active") || strings.Contains(log, "variable=resultFile") {
		t.Errorf("log\n%s", log)
	}
}

func TestGlobalOutputs(t *testing.T) {
	var out strings.Builder
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	t.Setenv("INPUT_NAME", "web")
	t.Setenv("INPUT_MASKED", "true")
	t.Setenv("INPUT_SCOPE", "global")
	f := newFake("web", unit{"loaded", "", "", "enabled"})
	if err := run(&task.Run{}, &system{run: f.run, isRoot: true}); err != nil {
		t.Fatal(err)
	}
	if log := out.String(); !strings.Contains(log, "variable=unitFileState;isOutput=true]masked") || strings.Contains(log, "activeState") {
		t.Errorf("log\n%s", log)
	}
}
