// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

// fake is a scheduler holding at most one task; calls lists the changes asked of it.
type fake struct {
	cur   *current
	err   error
	gets  []string
	calls []string
}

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

func taskXML(triggers, actions, settings, desc string) string {
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>` + desc + `</Description><URI>\Backup</URI></RegistrationInfo>
  <Triggers>` + triggers + `</Triggers>
  <Settings>` + settings + `</Settings>
  <Actions Context="Author">` + actions + `</Actions>
</Task>`
}

const (
	daily3   = `<CalendarTrigger><StartBoundary>2026-01-01T03:00:00</StartBoundary><ScheduleByDay><DaysInterval>1</DaysInterval></ScheduleByDay></CalendarTrigger>`
	backup   = `<Exec><Command>"C:\Tools\backup.exe"</Command><Arguments>/full</Arguments><WorkingDirectory>C:\Tools</WorkingDirectory></Exec>`
	enabledT = `<Enabled>true</Enabled>`
)

func system(triggers, actions, settings string) *current {
	return &current{Xml: taskXML(triggers, actions, settings, "nightly"), User: "SYSTEM", LogonType: 5}
}

// same are inputs matching system(daily3, backup, enabledT).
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

func TestRun(t *testing.T) {
	today := time.Now().Format("2006-01-02")
	utc3 := time.Date(2026, 1, 1, 3, 0, 0, 0, time.Local).UTC().Format(time.RFC3339)
	weekly := `<CalendarTrigger><StartBoundary>2026-01-01T03:00:00</StartBoundary><ScheduleByWeek><DaysOfWeek><Monday /><Friday /></DaysOfWeek><WeeksInterval>1</WeeksInterval></ScheduleByWeek></CalendarTrigger>`
	tests := []struct {
		name      string
		cur       *current
		inputs    map[string]string
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"the same task is kept", system(daily3, backup, enabledT), same, false, "", false},
		{"empty optional inputs are kept", system(daily3, backup, ""), map[string]string{}, false, "", false},
		{"a start boundary in UTC is the same local time", system(strings.Replace(daily3, "2026-01-01T03:00:00", utc3, 1), backup, ""), same, false, "", false},
		{"only the time differs", system(daily3, backup, enabledT), with(same, "STARTTIME", "04:15"), false,
			`save \|Backup create=false {"Trigger":{"Type":2,"Start":"` + today + `T04:15:00","Days":0}} pw=""`, true},
		{"a new program keeps the arguments and folder", system(daily3, backup, enabledT), with(same, "COMMAND", `C:\Tools\backup2.exe`), false,
			`save \|Backup create=false {"Action":{"Command":"C:\\Tools\\backup2.exe","Arguments":"/full","WorkingDirectory":"C:\\Tools"}} pw=""`, true},
		{"new arguments", system(daily3, backup, enabledT), with(same, "ARGUMENTS", "/quick"), false,
			`save \|Backup create=false {"Action":{"Command":"C:\\Tools\\backup.exe","Arguments":"/quick","WorkingDirectory":"C:\\Tools"}} pw=""`, true},
		{"the path matches without case", system(daily3, backup, enabledT), with(same, "COMMAND", `c:\TOOLS\Backup.EXE`, "WORKINGDIRECTORY", `c:\tools`), false, "", false},
		{"two actions become one", system(daily3, backup+backup, enabledT), same, false,
			`save \|Backup create=false {"Action":{"Command":"C:\\Tools\\backup.exe","Arguments":"/full","WorkingDirectory":"C:\\Tools"}} pw=""`, true},
		{"a COM action is replaced", system(daily3, `<ComHandler><ClassId>{x}</ClassId></ComHandler>`, enabledT), same, false,
			`save \|Backup create=false {"Action":{"Command":"C:\\Tools\\backup.exe","Arguments":"","WorkingDirectory":""}} pw=""`, true},
		{"run as network service", system(daily3, backup, enabledT), with(same, "USER", "network service"), false,
			`save \|Backup create=false {"User":"NT AUTHORITY\\NETWORK SERVICE","LogonType":5} pw=""`, true},
		{"the system account by its SID", &current{Xml: taskXML(daily3, backup, "", "nightly"), User: "S-1-5-18"}, same, false, "", false},
		{"run as an account", system(daily3, backup, enabledT), with(same, "USER", `CORP\svc-backup`, "PASSWORD", "Pa55 w0rd!"), false,
			`save \|Backup create=false {"User":"CORP\\svc-backup","LogonType":1} pw="Pa55 w0rd!"`, true},
		{"the same account is kept", &current{Xml: taskXML(daily3, backup, "", "nightly"), User: `PC1\bob`, LogonType: 1}, with(same, "USER", `.\bob`, "PASSWORD", "pw"), false, "", false},
		{"an account without a stored password gets one", &current{Xml: taskXML(daily3, backup, "", "nightly"), User: `PC1\bob`, LogonType: 3}, with(same, "USER", `bob`, "PASSWORD", "pw"), false,
			`save \|Backup create=false {"User":"bob","LogonType":1} pw="pw"`, true},
		{"highest run level", system(daily3, backup, enabledT), with(same, "RUNLEVEL", "highest"), false, `save \|Backup create=false {"RunLevel":1} pw=""`, true},
		{"disable", system(daily3, backup, enabledT), with(same, "ENABLED", "false"), false, `save \|Backup create=false {"Enabled":false} pw=""`, true},
		{"enable", system(daily3, backup, "<Enabled>false</Enabled>"), same, false, `save \|Backup create=false {"Enabled":true} pw=""`, true},
		{"new description", system(daily3, backup, enabledT), with(same, "DESCRIPTION", "weekly"), false, `save \|Backup create=false {"Description":"weekly"} pw=""`, true},
		{"weekly days in any order", system(weekly, backup, enabledT), with(same, "TRIGGER", "weekly", "DAYSOFWEEK", "friday\nMonday"), false, "", false},
		{"weekly days differ", system(weekly, backup, enabledT), with(same, "TRIGGER", "weekly", "DAYSOFWEEK", "Monday, Sunday"), false,
			`save \|Backup create=false {"Trigger":{"Type":3,"Start":"` + today + `T03:00:00","Days":3}} pw=""`, true},
		{"once on another day", system(`<TimeTrigger><StartBoundary>2027-01-31T03:00:00</StartBoundary></TimeTrigger>`, backup, enabledT),
			with(same, "TRIGGER", "once", "STARTDATE", "2027-02-01"), false, `save \|Backup create=false {"Trigger":{"Type":1,"Start":"2027-02-01T03:00:00","Days":0}} pw=""`, true},
		{"once is kept", system(`<TimeTrigger><StartBoundary>2027-01-31T03:00:00</StartBoundary></TimeTrigger>`, backup, enabledT),
			with(same, "TRIGGER", "once", "STARTDATE", "2027-01-31"), false, "", false},
		{"daily every two days is changed", system(strings.Replace(daily3, "<DaysInterval>1", "<DaysInterval>2", 1), backup, enabledT), same, false,
			`save \|Backup create=false {"Trigger":{"Type":2,"Start":"` + today + `T03:00:00","Days":0}} pw=""`, true},
		{"a disabled trigger is changed", system(strings.Replace(daily3, "</StartBoundary>", "</StartBoundary><Enabled>false</Enabled>", 1), backup, enabledT), same, false,
			`save \|Backup create=false {"Trigger":{"Type":2,"Start":"` + today + `T03:00:00","Days":0}} pw=""`, true},
		{"two triggers become one", system(daily3+daily3, backup, enabledT), same, false,
			`save \|Backup create=false {"Trigger":{"Type":2,"Start":"` + today + `T03:00:00","Days":0}} pw=""`, true},
		{"startup is kept", system(`<BootTrigger><Enabled>true</Enabled></BootTrigger>`, backup, enabledT), with(same, "TRIGGER", "startup", "STARTTIME", ""), false, "", false},
		{"logon of one user is changed", system(`<LogonTrigger><UserId>PC1\bob</UserId></LogonTrigger>`, backup, enabledT), with(same, "TRIGGER", "logon", "STARTTIME", ""), false,
			`save \|Backup create=false {"Trigger":{"Type":9,"Start":"","Days":0}} pw=""`, true},
		{"several changes at once", system(daily3, backup, enabledT), with(same, "RUNLEVEL", "highest", "ENABLED", "false"), false,
			`save \|Backup create=false {"RunLevel":1,"Enabled":false} pw=""`, true},
		{"checkOnly changes nothing", system(daily3, backup, enabledT), with(same, "STARTTIME", "04:15"), true, "", true},
		{"create with defaults", nil, map[string]string{"COMMAND": `C:\Tools\backup.exe`}, false,
			`save \|Backup create=true {"Action":{"Command":"C:\\Tools\\backup.exe","Arguments":"","WorkingDirectory":""},"User":"SYSTEM","LogonType":5,"RunLevel":0,"Enabled":true} pw=""`, true},
		{"create with every setting", nil, with(same, "FOLDER", `\Minzo\Jobs\`, "ARGUMENTS", "/full", "WORKINGDIRECTORY", `C:\Tools`, "USER", `CORP\svc`, "PASSWORD", "pw", "RUNLEVEL", "highest", "ENABLED", "false"), false,
			`save \Minzo\Jobs|Backup create=true {"Action":{"Command":"C:\\Tools\\backup.exe","Arguments":"/full","WorkingDirectory":"C:\\Tools"},"Trigger":{"Type":2,"Start":"` + today + `T03:00:00","Days":0},"User":"CORP\\svc","LogonType":1,"RunLevel":1,"Enabled":false,"Description":"nightly"} pw="pw"`, true},
		{"checkOnly create changes nothing", nil, same, true, "", true},
		{"remove", system(daily3, backup, enabledT), map[string]string{"STATE": "absent", "FOLDER": `\Minzo\`}, false, `remove \Minzo|Backup`, true},
		{"absent is kept", nil, map[string]string{"STATE": "absent"}, false, "", false},
		{"checkOnly remove changes nothing", system(daily3, backup, enabledT), map[string]string{"STATE": "absent"}, true, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			t.Setenv("INPUT_NAME", "Backup")
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{cur: tt.cur}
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

func TestRunErrors(t *testing.T) {
	task.Out = &bytes.Buffer{}
	t.Setenv("INPUT_NAME", "Backup")
	f := &fake{}
	if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), "needs the input command") || len(f.calls) > 0 {
		t.Errorf("create without command: err %v calls %q", err, f.calls)
	}
	// A missing powershell.exe or a denied read stops the run before any change.
	f = &fake{err: errors.New("this task needs powershell.exe, which is not on the PATH")}
	t.Setenv("INPUT_COMMAND", `C:\Tools\backup.exe`)
	if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), "powershell.exe") || len(f.calls) > 0 {
		t.Errorf("missing tool: err %v calls %q", err, f.calls)
	}
	f = &fake{cur: &current{Xml: "<Task><Actions>"}}
	if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), "read the task") || len(f.calls) > 0 {
		t.Errorf("broken XML: err %v calls %q", err, f.calls)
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

func TestParse(t *testing.T) {
	j, err := parse(&current{Xml: taskXML(`<BootTrigger/><CalendarTrigger><StartBoundary>2026-01-01T03:00:00</StartBoundary><ScheduleByMonth/></CalendarTrigger>`,
		backup+`<SendEmail/>`, "", ""), User: "SYSTEM", RunLevel: 1})
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(j)
	want := `runs C:\Tools\backup.exe /full and (SendEmail action); triggers at startup and CalendarTrigger; as SYSTEM; run level highest; enabled true`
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
