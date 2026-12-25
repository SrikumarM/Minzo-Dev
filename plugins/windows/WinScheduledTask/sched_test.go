// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

// fake is a scheduler holding at most one task; calls lists the changes asked of it.
type fake struct {
	cur      *current
	err      error
	gets     []string
	calls    []string
	readyErr error
}

func (f *fake) Ready() error { return f.readyErr }
func (f *fake) Get(folder, name string) (*current, error) {
	f.gets = append(f.gets, folder+"|"+name)
	return f.cur, f.err
}

func (f *fake) Save(folder, name string, create bool, c change, password string) error {
	b, _ := json.Marshal(c)
	f.calls = append(f.calls, fmt.Sprintf("save %s|%s create=%v %s pw=%q", folder, name, create, b, password))
	return nil
}

func (f *fake) Remove(folder, name string) error {
	f.calls = append(f.calls, "remove "+folder+"|"+name)
	return nil
}

var (
	daily3 = trigger{Type: 2, Enabled: true, StartBoundary: "2026-01-01T03:00:00", DaysInterval: 1}
	backup = action{Command: `"C:\Tools\backup.exe"`, Arguments: "/full", WorkingDirectory: `C:\Tools`}
)

// reported passes c through JSON, as the Windows side reads a task: numbers become float64 and
// empty properties come back empty.
func reported(c *current) *current {
	b, err := json.Marshal(c)
	if err != nil {
		panic(err)
	}
	var out current
	if err := json.Unmarshal(b, &out); err != nil {
		panic(err)
	}
	return &out
}

// system is a task run as SYSTEM with the settings a new task has.
func system(ts []trigger, as []action, enabled bool) *current {
	return reported(&current{User: "SYSTEM", LogonType: 5, Actions: as, Triggers: ts, Settings: map[string]any{
		"AllowDemandStart": true, "AllowHardTerminate": true, "Compatibility": 2, "DeleteExpiredTaskAfter": "", "DisallowStartIfOnBatteries": false,
		"Enabled": enabled, "ExecutionTimeLimit": "PT72H", "Hidden": false, "MultipleInstances": 2, "Priority": 7, "RestartCount": 0, "RestartInterval": "",
		"RunOnlyIfIdle": false, "RunOnlyIfNetworkAvailable": false, "StartWhenAvailable": false, "StopIfGoingOnBatteries": false, "WakeToRun": false},
		Info: map[string]any{"Author": `PC1\admin`, "Date": "2026-01-01T00:00:00", "Description": "nightly", "Source": "", "Version": ""}})
}

func ts(t ...trigger) []trigger { return t }
func as(a ...action) []action   { return a }

func edit[T any](v T, f func(*T)) T {
	f(&v)
	return v
}

// same are inputs matching system(ts(daily3), as(backup), true).
var same = map[string]string{"COMMAND": `C:\Tools\backup.exe`, "TRIGGER": "daily", "STARTTIME": "03:00", "USER": "SYSTEM", "ENABLED": "true", "DESCRIPTION": "nightly"}

func with(base map[string]string, kv ...string) map[string]string {
	m := map[string]string{}
	for k, v := range base {
		m[k] = v
	}
	for i := 0; i < len(kv); i += 2 {
		if kv[i+1] == "" {
			delete(m, kv[i])
		} else {
			m[kv[i]] = kv[i+1]
		}
	}
	return m
}

// listInputs are same with the actions and triggers inputs in place of the single ones.
var listInputs = with(same, "COMMAND", "", "TRIGGER", "", "STARTTIME", "",
	"ACTIONS", "- path: 'C:\\Tools\\backup.exe'\n  arguments: /full\n  working_directory: C:\\Tools\n",
	"TRIGGERS", `[{"type": "daily", "startBoundary": "2026-01-01T03:00:00"}]`)

func TestRun(t *testing.T) {
	today := time.Now().Format("2006-01-02")
	utc3 := time.Date(2026, 1, 1, 3, 0, 0, 0, time.Local).UTC().Format(time.RFC3339)
	weekly := trigger{Type: 3, Enabled: true, StartBoundary: "2026-01-01T03:00:00", WeeksInterval: 1, DaysOfWeek: 2 | 32}
	once := trigger{Type: 1, Enabled: true, StartBoundary: "2027-01-31T03:00:00"}
	base := system(ts(daily3), as(backup), true)
	account := func(user string, logon int) *current {
		return edit(*reported(base), func(c *current) { c.User, c.LogonType = user, logon }).ptr()
	}
	tests := []struct {
		name      string
		cur       *current
		inputs    map[string]string
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"the same task is kept", base, same, false, "", false},
		{"empty optional inputs are kept", base, map[string]string{}, false, "", false},
		{"a start boundary in UTC is the same local time", system(ts(edit(daily3, func(t *trigger) { t.StartBoundary = utc3 })), as(backup), true), same, false, "", false},
		{"only the time differs", base, with(same, "STARTTIME", "04:15"), false,
			`save \|Backup create=false {"Triggers":[{"Type":2,"Enabled":true,"StartBoundary":"` + today + `T04:15:00","DaysInterval":1}]} pw=""`, true},
		{"a new program keeps the arguments and folder", base, with(same, "COMMAND", `C:\Tools\backup2.exe`), false,
			`save \|Backup create=false {"Actions":[{"Command":"C:\\Tools\\backup2.exe","Arguments":"/full","WorkingDirectory":"C:\\Tools"}]} pw=""`, true},
		{"new arguments", base, with(same, "ARGUMENTS", "/quick"), false,
			`save \|Backup create=false {"Actions":[{"Command":"C:\\Tools\\backup.exe","Arguments":"/quick","WorkingDirectory":"C:\\Tools"}]} pw=""`, true},
		{"the path matches without case", base, with(same, "COMMAND", `c:\TOOLS\Backup.EXE`, "WORKINGDIRECTORY", `c:\tools`), false, "", false},
		{"two actions become one", system(ts(daily3), as(backup, backup), true), same, false,
			`save \|Backup create=false {"Actions":[{"Command":"C:\\Tools\\backup.exe","Arguments":"/full","WorkingDirectory":"C:\\Tools"}]} pw=""`, true},
		{"a COM action is replaced", system(ts(daily3), as(action{Type: 5}), true), same, false,
			`save \|Backup create=false {"Actions":[{"Command":"C:\\Tools\\backup.exe","Arguments":"","WorkingDirectory":""}]} pw=""`, true},
		{"run as network service", base, with(same, "USER", "network service"), false,
			`save \|Backup create=false {"User":"NT AUTHORITY\\NETWORK SERVICE","LogonType":5} pw=""`, true},
		{"the system account by its SID", account("S-1-5-18", 0), same, false, "", false},
		{"run as an account", base, with(same, "USER", `CORP\svc-backup`, "PASSWORD", "Pa55 w0rd!"), false,
			`save \|Backup create=false {"User":"CORP\\svc-backup","LogonType":1} pw="Pa55 w0rd!"`, true},
		{"the same account is kept", account(`PC1\bob`, 1), with(same, "USER", `.\bob`, "PASSWORD", "pw"), false, "", false},
		{"an account without a stored password gets one", account(`PC1\bob`, 3), with(same, "USER", `bob`, "PASSWORD", "pw"), false,
			`save \|Backup create=false {"User":"bob","LogonType":1} pw="pw"`, true},
		{"updatePassword sets the same account's password", account(`PC1\bob`, 1), with(same, "USER", `.\bob`, "PASSWORD", "pw", "UPDATEPASSWORD", "true"), false,
			`save \|Backup create=false {"User":".\\bob","LogonType":1} pw="pw"`, true},
		{"s4u needs no password", account(`PC1\bob`, 1), with(same, "USER", `bob`, "LOGONTYPE", "s4u"), false,
			`save \|Backup create=false {"User":"bob","LogonType":2} pw=""`, true},
		{"s4u is kept", account(`PC1\bob`, 2), with(same, "USER", `bob`, "LOGONTYPE", "s4u"), false, "", false},
		{"interactive token", account(`PC1\bob`, 1), with(same, "USER", `bob`, "LOGONTYPE", "interactive_token"), false,
			`save \|Backup create=false {"User":"bob","LogonType":3} pw=""`, true},
		{"interactive token or password with a password", account(`PC1\bob`, 3), with(same, "USER", `bob`, "LOGONTYPE", "interactive_token_or_password", "PASSWORD", "pw"), false,
			`save \|Backup create=false {"User":"bob","LogonType":6} pw="pw"`, true},
		{"system with service_account is kept", base, with(same, "LOGONTYPE", "service_account"), false, "", false},
		{"run as a group, SYSTEM gives way", base, with(same, "GROUP", "Users"), false, `save \|Backup create=false {"Group":"Users"} pw=""`, true},
		{"the same group is kept", edit(*reported(base), func(c *current) { c.User, c.Group, c.LogonType = "", `BUILTIN\Users`, 4 }).ptr(),
			with(same, "USER", "", "GROUP", "users", "LOGONTYPE", "group"), false, "", false},
		{"a group task runs as SYSTEM again", edit(*reported(base), func(c *current) { c.User, c.Group, c.LogonType = "", `BUILTIN\Users`, 4 }).ptr(), same, false,
			`save \|Backup create=false {"User":"SYSTEM","LogonType":5} pw=""`, true},
		{"display name", base, with(same, "DISPLAYNAME", "Backup job"), false, `save \|Backup create=false {"DisplayName":"Backup job"} pw=""`, true},
		{"highest run level", base, with(same, "RUNLEVEL", "highest"), false, `save \|Backup create=false {"RunLevel":1} pw=""`, true},
		{"disable", base, with(same, "ENABLED", "false"), false, `save \|Backup create=false {"Settings":{"Enabled":false}} pw=""`, true},
		{"enable", system(ts(daily3), as(backup), false), same, false, `save \|Backup create=false {"Settings":{"Enabled":true}} pw=""`, true},
		{"new description", base, with(same, "DESCRIPTION", "weekly"), false, `save \|Backup create=false {"Info":{"Description":"weekly"}} pw=""`, true},
		{"weekly days in any order", system(ts(weekly), as(backup), true), with(same, "TRIGGER", "weekly", "DAYSOFWEEK", "friday\nMonday"), false, "", false},
		{"weekly days differ", system(ts(weekly), as(backup), true), with(same, "TRIGGER", "weekly", "DAYSOFWEEK", "Monday, Sunday"), false,
			`save \|Backup create=false {"Triggers":[{"Type":3,"Enabled":true,"StartBoundary":"` + today + `T03:00:00","WeeksInterval":1,"DaysOfWeek":3}]} pw=""`, true},
		{"once on another day", system(ts(once), as(backup), true), with(same, "TRIGGER", "once", "STARTDATE", "2027-02-01"), false,
			`save \|Backup create=false {"Triggers":[{"Type":1,"Enabled":true,"StartBoundary":"2027-02-01T03:00:00"}]} pw=""`, true},
		{"once is kept", system(ts(once), as(backup), true), with(same, "TRIGGER", "once", "STARTDATE", "2027-01-31"), false, "", false},
		{"daily every two days is changed", system(ts(edit(daily3, func(t *trigger) { t.DaysInterval = 2 })), as(backup), true), same, false,
			`save \|Backup create=false {"Triggers":[{"Type":2,"Enabled":true,"StartBoundary":"` + today + `T03:00:00","DaysInterval":1}]} pw=""`, true},
		{"a disabled trigger is changed", system(ts(edit(daily3, func(t *trigger) { t.Enabled = false })), as(backup), true), same, false,
			`save \|Backup create=false {"Triggers":[{"Type":2,"Enabled":true,"StartBoundary":"` + today + `T03:00:00","DaysInterval":1}]} pw=""`, true},
		{"two triggers become one", system(ts(daily3, daily3), as(backup), true), same, false,
			`save \|Backup create=false {"Triggers":[{"Type":2,"Enabled":true,"StartBoundary":"` + today + `T03:00:00","DaysInterval":1}]} pw=""`, true},
		{"startup is kept", system(ts(trigger{Type: 8, Enabled: true}), as(backup), true), with(same, "TRIGGER", "startup", "STARTTIME", ""), false, "", false},
		{"logon of one user is changed", system(ts(trigger{Type: 9, Enabled: true, UserId: `PC1\bob`}), as(backup), true), with(same, "TRIGGER", "logon", "STARTTIME", ""), false,
			`save \|Backup create=false {"Triggers":[{"Type":9,"Enabled":true}]} pw=""`, true},
		{"several changes at once", base, with(same, "RUNLEVEL", "highest", "ENABLED", "false"), false,
			`save \|Backup create=false {"RunLevel":1,"Settings":{"Enabled":false}} pw=""`, true},
		{"the lists match the task", base, listInputs, false, "", false},
		{"a list action is exact: no arguments", base, with(listInputs, "ACTIONS", `[{"path": "C:/Tools/backup.exe", "workingDirectory": "C:/Tools"}]`), false,
			`save \|Backup create=false {"Actions":[{"Command":"C:/Tools/backup.exe","Arguments":"","WorkingDirectory":"C:/Tools"}]} pw=""`, true},
		{"a second action", base, with(listInputs, "ACTIONS", "- path: C:\\Tools\\backup.exe\n  arguments: /full\n  working_directory: C:\\Tools\n- path: C:\\Tools\\report.exe\n"), false,
			`save \|Backup create=false {"Actions":[{"Command":"C:\\Tools\\backup.exe","Arguments":"/full","WorkingDirectory":"C:\\Tools"},{"Command":"C:\\Tools\\report.exe","Arguments":"","WorkingDirectory":""}]} pw=""`, true},
		{"a list trigger compares the start date", base, with(listInputs, "TRIGGERS", `[{"type": "daily", "startBoundary": "2026-02-01T03:00:00"}]`), false,
			`save \|Backup create=false {"Triggers":[{"Type":2,"Enabled":true,"StartBoundary":"2026-02-01T03:00:00","DaysInterval":1}]} pw=""`, true},
		{"a second trigger", base, with(listInputs, "TRIGGERS", "- type: daily\n  start_boundary: 2026-01-01T03:00:00\n- type: boot\n  delay: PT5M\n"), false,
			`save \|Backup create=false {"Triggers":[{"Type":2,"Enabled":true,"StartBoundary":"2026-01-01T03:00:00","DaysInterval":1},{"Type":8,"Enabled":true,"Delay":"PT5M"}]} pw=""`, true},
		{"no triggers", base, with(listInputs, "TRIGGERS", "[]"), false, `save \|Backup create=false {"Triggers":[]} pw=""`, true},
		{"no triggers is kept", system(nil, as(backup), true), with(listInputs, "TRIGGERS", "[]"), false, "", false},
		{"settings that match", base, with(same, "ALLOWDEMANDSTART", "true", "PRIORITY", "7", "EXECUTIONTIMELIMIT", "P3D", "MULTIPLEINSTANCES", "2", "COMPATIBILITY", "2"), false, "", false},
		{"every setting changes", base, with(same, "ALLOWDEMANDSTART", "false", "ALLOWHARDTERMINATE", "false", "COMPATIBILITY", "4", "DISALLOWSTARTIFONBATTERIES", "true",
			"EXECUTIONTIMELIMIT", "PT1H", "HIDDEN", "true", "MULTIPLEINSTANCES", "0", "PRIORITY", "4", "RESTARTCOUNT", "3", "RESTARTINTERVAL", "PT5M", "RUNONLYIFIDLE", "true",
			"RUNONLYIFNETWORKAVAILABLE", "true", "STARTWHENAVAILABLE", "true", "STOPIFGOINGONBATTERIES", "true", "WAKETORUN", "true"), false,
			`save \|Backup create=false {"Settings":{"AllowDemandStart":false,"AllowHardTerminate":false,"Compatibility":4,"DisallowStartIfOnBatteries":true,"ExecutionTimeLimit":"PT1H","Hidden":true,"MultipleInstances":0,"Priority":4,"RestartCount":3,"RestartInterval":"PT5M","RunOnlyIfIdle":true,"RunOnlyIfNetworkAvailable":true,"StartWhenAvailable":true,"StopIfGoingOnBatteries":true,"WakeToRun":true}} pw=""`, true},
		{"a restart count with the task's interval", edit(*reported(base), func(c *current) { c.Settings["RestartInterval"] = "PT1M" }).ptr(), with(same, "RESTARTCOUNT", "2"), false,
			`save \|Backup create=false {"Settings":{"RestartCount":2}} pw=""`, true},
		{"delete when expired, with an end boundary", base, with(listInputs, "DELETEEXPIREDTASKAFTER", "P30D",
			"TRIGGERS", `[{"type": "daily", "startBoundary": "2026-01-01T03:00:00", "endBoundary": "2027-01-01T00:00:00"}]`), false,
			`save \|Backup create=false {"Triggers":[{"Type":2,"Enabled":true,"StartBoundary":"2026-01-01T03:00:00","EndBoundary":"2027-01-01T00:00:00","DaysInterval":1}],"Settings":{"DeleteExpiredTaskAfter":"P30D"}} pw=""`, true},
		{"durations compare by length", edit(*reported(base), func(c *current) { c.Settings["ExecutionTimeLimit"] = "PT60M" }).ptr(), with(same, "EXECUTIONTIMELIMIT", "pt1h"), false, "", false},
		{"registration info", base, with(same, "AUTHOR", "Ops", "DATE", "2027-01-01T00:00:00", "SOURCE", "Minzo", "VERSION", "1.2"), false,
			`save \|Backup create=false {"Info":{"Author":"Ops","Date":"2027-01-01T00:00:00","Source":"Minzo","Version":"1.2"}} pw=""`, true},
		{"registration info that matches", base, with(same, "AUTHOR", `PC1\admin`, "DATE", "2026-01-01T00:00:00"), false, "", false},
		{"checkOnly changes nothing", base, with(same, "STARTTIME", "04:15"), true, "", true},
		{"create with defaults", nil, map[string]string{"COMMAND": `C:\Tools\backup.exe`}, false,
			`save \|Backup create=true {"Actions":[{"Command":"C:\\Tools\\backup.exe","Arguments":"","WorkingDirectory":""}],"User":"SYSTEM","LogonType":5,"RunLevel":0,"Settings":{"Enabled":true}} pw=""`, true},
		{"create with every setting", nil, with(same, "FOLDER", `\Minzo\Jobs\`, "ARGUMENTS", "/full", "WORKINGDIRECTORY", `C:\Tools`, "USER", `CORP\svc`, "PASSWORD", "pw", "RUNLEVEL", "highest", "ENABLED", "false"), false,
			`save \Minzo\Jobs|Backup create=true {"Actions":[{"Command":"C:\\Tools\\backup.exe","Arguments":"/full","WorkingDirectory":"C:\\Tools"}],"Triggers":[{"Type":2,"Enabled":true,"StartBoundary":"` + today + `T03:00:00","DaysInterval":1}],"User":"CORP\\svc","LogonType":1,"RunLevel":1,"Settings":{"Enabled":false},"Info":{"Description":"nightly"}} pw="pw"`, true},
		{"create from lists as a group", nil, with(listInputs, "GROUP", "Users", "HIDDEN", "true"), false,
			`save \|Backup create=true {"Actions":[{"Command":"C:\\Tools\\backup.exe","Arguments":"/full","WorkingDirectory":"C:\\Tools"}],"Triggers":[{"Type":2,"Enabled":true,"StartBoundary":"2026-01-01T03:00:00","DaysInterval":1}],"Group":"Users","RunLevel":0,"Settings":{"Enabled":true,"Hidden":true},"Info":{"Description":"nightly"}} pw=""`, true},
		{"checkOnly create changes nothing", nil, same, true, "", true},
		{"remove", base, map[string]string{"STATE": "absent", "FOLDER": `\Minzo\`}, false, `remove \Minzo|Backup`, true},
		{"absent is kept", nil, map[string]string{"STATE": "absent"}, false, "", false},
		{"checkOnly remove changes nothing", base, map[string]string{"STATE": "absent"}, true, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			t.Setenv("INPUT_NAME", "Backup")
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			var cur *current
			if tt.cur != nil {
				cur = reported(tt.cur) // each run gets its own copy
			}
			f := &fake{cur: cur}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %s changed %v\nwant  %s %v\nlog:\n%s", got, r.Changed, tt.calls, tt.changed, out.String())
			}
			if tt.checkOnly && !strings.Contains(out.String(), "Would ") {
				t.Errorf("checkOnly logged no Would line:\n%s", out.String())
			}
		})
	}
}

func (c current) ptr() *current { return &c }

func TestRunErrors(t *testing.T) {
	task.Out = &bytes.Buffer{}
	t.Setenv("INPUT_NAME", "Backup")
	f := &fake{}
	if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), "needs the input command or actions") || len(f.calls) > 0 {
		t.Errorf("create without command: err %v calls %q", err, f.calls)
	}
	// A missing powershell.exe or a denied read stops the run before any change.
	f = &fake{err: errors.New("this task needs powershell.exe, which is not on the PATH")}
	t.Setenv("INPUT_COMMAND", `C:\Tools\backup.exe`)
	if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), "powershell.exe") || len(f.calls) > 0 {
		t.Errorf("missing tool: err %v calls %q", err, f.calls)
	}
	// Settings Task Scheduler would refuse fail after the read, before any change.
	for _, c := range []struct{ k, v, want string }{
		{"DELETEEXPIREDTASKAFTER", "P30D", "endBoundary"},
		{"RESTARTCOUNT", "3", "restartInterval"},
	} {
		t.Run(c.k, func(t *testing.T) {
			t.Setenv("INPUT_"+c.k, c.v)
			for _, cur := range []*current{nil, system(ts(daily3), as(backup), true)} {
				f := &fake{cur: cur}
				if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), c.want) || len(f.calls) > 0 {
					t.Errorf("err %v calls %q", err, f.calls)
				}
			}
		})
	}
}

func TestPasswordMasked(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	const pw = "S3cret;Pa%ss]word"
	for k, v := range with(same, "USER", `CORP\svc`, "PASSWORD", pw, "STARTTIME", "05:00") {
		t.Setenv("INPUT_"+k, v)
	}
	t.Setenv("INPUT_NAME", "Backup")
	f := &fake{}
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitN(out.String(), "\n", 2)
	if lines[0] != "##mz[task.setsecret]"+task.Escape(pw) {
		t.Errorf("first line %q, want the setsecret command", lines[0])
	}
	if strings.Contains(lines[1], pw) || strings.Contains(lines[1], task.Escape(pw)) {
		t.Errorf("the password reached the log:\n%s", out.String())
	}
	if len(f.calls) != 1 || !strings.HasSuffix(f.calls[0], fmt.Sprintf("pw=%q", pw)) || strings.Count(f.calls[0], "S3cret") != 1 {
		t.Errorf("the password is not passed apart from the change: %q", f.calls)
	}
}

func TestFolders(t *testing.T) {
	task.Out = &bytes.Buffer{}
	t.Setenv("INPUT_NAME", "Backup")
	for in, want := range map[string]string{"": `\|Backup`, `\`: `\|Backup`, `\Minzo\`: `\Minzo|Backup`, `\Minzo\A b\`: `\Minzo\A b|Backup`} {
		t.Setenv("INPUT_FOLDER", in)
		f := &fake{}
		t.Setenv("INPUT_STATE", "absent")
		if err := run(&task.Run{}, f); err != nil || strings.Join(f.gets, ",") != want {
			t.Errorf("folder %q: gets %q err %v, want %q", in, f.gets, err, want)
		}
	}
}

func TestString(t *testing.T) {
	c := system(ts(trigger{Type: 8, Enabled: true}, trigger{Type: 4, Enabled: false, StartBoundary: "2026-01-01T03:00:00", DaysOfMonth: 1 | 1<<14, RunOnLastDayOfMonth: true},
		trigger{Type: 12}), as(edit(backup, func(a *action) { a.Command = `C:\Tools\backup.exe` }), action{Type: 6}), true)
	c.RunLevel = 1
	tidy(c)
	got := c.String()
	want := `runs C:\Tools\backup.exe /full and (SendEmail action); triggers at startup and monthly on day 1, 15, last at 03:00 (disabled) and trigger type 12 (disabled); as SYSTEM; run level highest; enabled true`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestSameAccount(t *testing.T) {
	for _, c := range []struct {
		want, have string
		same       bool
	}{
		{"SYSTEM", `NT AUTHORITY\SYSTEM`, true}, {"system", "S-1-5-18", true}, {"LOCAL SERVICE", "S-1-5-19", true},
		{"NETWORK SERVICE", "LOCAL SERVICE", false}, {"SYSTEM", "bob", false}, {`.\bob`, `PC1\BOB`, true}, {"bob", `PC1\bob`, true},
		{`CORP\bob`, `PC1\bob`, false}, {`CORP\bob`, "bob", true}, {"bob", "alice", false},
	} {
		if got := sameAccount(c.want, c.have); got != c.same {
			t.Errorf("sameAccount(%q, %q) = %v", c.want, c.have, got)
		}
	}
}

// TestNotReady: an agent that cannot make the change, such as one that is not an administrator, fails before
// it, so the step reports no change; checkOnly still reports it.
func TestNotReady(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "Backup")
	t.Setenv("INPUT_COMMAND", `C:\Tools\backup.exe`)
	notReady := errors.New("this change needs an agent running as administrator")
	f := &fake{}
	f.readyErr = notReady
	r := &task.Run{}
	if err := run(r, f); !errors.Is(err, notReady) || r.Changed || len(f.calls) > 0 {
		t.Errorf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, f); err != nil || !r.Changed {
		t.Errorf("checkOnly: err %v, changed %v", err, r.Changed)
	}
}
