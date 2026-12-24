// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// valid is a full set of inputs for an existing task; each case below spoils one part of it.
var valid = map[string]string{"name": "MinzoBackup", "folder": `\Minzo\`, "command": `C:\Tools\backup.exe`, "trigger": "weekly",
	"startTime": "03:00", "daysOfWeek": "Monday", "user": "SYSTEM", "runLevel": "limited", "enabled": "true"}

func spoil(kv ...string) map[string]string {
	m := map[string]string{}
	for k, v := range valid {
		m[k] = v
	}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

// TestInvalidInputs: Get is the read allowed; the fake holds an existing task for every name.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"name missing", spoil("name", ""), "name is required"},
		{"name spaces", spoil("name", "   "), "name is required"},
		{"name newline only", spoil("name", "\n"), "name is required"},
		{"name with a new line", spoil("name", "a\nb"), "the input name"},
		{"name with a tab", spoil("name", "a\tb"), "the input name"},
		{"name with a dash first", spoil("name", "-Force"), "the input name"},
		{"name dot dot", spoil("name", ".."), "the input name"},
		{"name ends with a dot", spoil("name", "backup."), "the input name"},
		{"name device", spoil("name", "CON"), "the input name"},
		{"name device with extension", spoil("name", "lpt1.txt"), "the input name"},
		{"name too long", spoil("name", strings.Repeat("n", 201)), "the input name"},
		{"folder without a backslash", spoil("folder", "Minzo"), "the input folder"},
		{"folder without the last backslash", spoil("folder", `\Minzo`), "the input folder"},
		{"folder without the first backslash", spoil("folder", `Minzo\`), "the input folder"},
		{"folder double backslash", spoil("folder", `\\`), "the input folder"},
		{"folder empty segment", spoil("folder", `\a\\b\`), "the input folder"},
		{"folder dot dot", spoil("folder", `\..\`), "the input folder"},
		{"folder with a pipe", spoil("folder", `\a|b\`), "the input folder"},
		{"folder dash", spoil("folder", `\-x\`), "the input folder"},
		{"folder slash", spoil("folder", `/Minzo/`), "the input folder"},
		{"folder new line", spoil("folder", "\\a\nb\\"), "the input folder"},
		{"state unknown", spoil("state", "removed"), "the input state"},
		{"command relative", spoil("command", `backup.exe`), "the input command"},
		{"command dot relative", spoil("command", `.\backup.exe`), "the input command"},
		{"command dot dot", spoil("command", `C:\Tools\..\Windows\cmd.exe`), "the input command"},
		{"command drive relative", spoil("command", `C:backup.exe`), "the input command"},
		{"command rooted without a drive", spoil("command", `\Tools\backup.exe`), "the input command"},
		{"command share", spoil("command", `\\server\share\x.exe`), "the input command"},
		{"command device path", spoil("command", `\\?\C:\x.exe`), "the input command"},
		{"command drive root", spoil("command", `C:\`), "the input command"},
		{"command folder", spoil("command", `C:\Tools\`), "the input command"},
		{"command unix", spoil("command", `/usr/bin/x`), "the input command"},
		{"command with a new line", spoil("command", "C:\\a.exe\nC:\\b.exe"), "the input command"},
		{"command with a quote", spoil("command", `C:\a".exe`), "the input command"},
		{"command dash", spoil("command", `-x`), "the input command"},
		{"arguments with a new line", spoil("arguments", "/a\n/b"), "the input arguments"},
		{"arguments without command", spoil("command", "", "arguments", "/full"), "the input arguments"},
		{"working folder without command", spoil("command", "", "workingDirectory", `C:\Tools`), "the input workingDirectory"},
		{"working folder relative", spoil("workingDirectory", `Tools`), "the input workingDirectory"},
		{"working folder dot dot", spoil("workingDirectory", `C:\a\..`), "the input workingDirectory"},
		{"trigger unknown", spoil("trigger", "hourly"), "the input trigger"},
		{"start time missing", spoil("startTime", ""), "the input startTime"},
		{"start time spaces", spoil("startTime", "   "), "the input startTime"},
		{"start time 24:00", spoil("startTime", "24:00"), "the input startTime"},
		{"start time one digit", spoil("startTime", "3:00"), "the input startTime"},
		{"start time seconds", spoil("startTime", "03:00:00"), "the input startTime"},
		{"start time word", spoil("startTime", "noon"), "the input startTime"},
		{"start time negative", spoil("startTime", "-1"), "the input startTime"},
		{"start time huge", spoil("startTime", "99999999999999999999"), "the input startTime"},
		{"start date for weekly", spoil("startDate", "2027-01-31"), "the input startDate"},
		{"once without a date", spoil("trigger", "once", "daysOfWeek", ""), "the input startDate"},
		{"once with a bad date", spoil("trigger", "once", "daysOfWeek", "", "startDate", "2027-13-40"), "the input startDate"},
		{"once with a short date", spoil("trigger", "once", "daysOfWeek", "", "startDate", "2027-1-5"), "the input startDate"},
		{"once with days", spoil("trigger", "once", "startDate", "2027-01-31"), "the input daysOfWeek"},
		{"weekly without days", spoil("daysOfWeek", ""), "the input daysOfWeek"},
		{"weekly days newline only", spoil("daysOfWeek", "\n\n"), "the input daysOfWeek"},
		{"weekly day unknown", spoil("daysOfWeek", "Monday\nFunday"), "the input daysOfWeek"},
		{"weekly day number", spoil("daysOfWeek", "1"), "the input daysOfWeek"},
		{"weekly day short", spoil("daysOfWeek", "Mon"), "the input daysOfWeek"},
		{"daily with days", spoil("trigger", "daily"), "the input daysOfWeek"},
		{"startup with a time", spoil("trigger", "startup", "daysOfWeek", ""), "the input startTime"},
		{"logon with days", spoil("trigger", "logon", "startTime", ""), "the input daysOfWeek"},
		{"time without trigger", spoil("trigger", "", "daysOfWeek", ""), "the input startTime"},
		{"user with a semicolon", spoil("user", "x;echo INJECTED"), "the input user"},
		{"user with a subexpression", spoil("user", "$(echo INJECTED)", "password", "pw"), "the input user"},
		{"user with a backtick", spoil("user", "x`y", "password", "pw"), "the input user"},
		{"user with a quote", spoil("user", `x"y`, "password", "pw"), "the input user"},
		{"user with a pipe", spoil("user", "x|y", "password", "pw"), "the input user"},
		{"user with an ampersand", spoil("user", "x&y", "password", "pw"), "the input user"},
		{"user dash", spoil("user", "-x", "password", "pw"), "the input user"},
		{"user two backslashes", spoil("user", `a\b\c`, "password", "pw"), "the input user"},
		{"user domain only", spoil("user", `CORP\`, "password", "pw"), "the input user"},
		{"user dot only", spoil("user", `.\.`, "password", "pw"), "the input user"},
		{"user upn", spoil("user", "bob@corp.example", "password", "pw"), "the input user"},
		{"user new line", spoil("user", "bob\nalice", "password", "pw"), "the input user"},
		{"user too long", spoil("user", strings.Repeat("u", 65), "password", "pw"), "the input user"},
		{"account without password", spoil("user", `CORP\svc`), "the input password"},
		{"account with a blank password", spoil("user", `CORP\svc`, "password", "  "), "the input password"},
		{"password with system", spoil("password", "pw"), "the input password"},
		{"password with local service", spoil("user", "LOCAL SERVICE", "password", "pw"), "the input password"},
		{"run level unknown", spoil("runLevel", "admin"), "the input runLevel"},
		{"enabled yes", spoil("enabled", "yes"), "the input enabled"},
		{"enabled 1", spoil("enabled", "1"), "the input enabled"},
		{"description new line", spoil("description", "a\nb"), "the input description"},
		{"absent with a bad trigger", spoil("state", "absent", "trigger", "hourly"), "the input trigger"},
		{"absent with a bad command", spoil("state", "absent", "command", "backup.exe"), "the input command"},
		{"absent with a bad folder", spoil("state", "absent", "folder", `\..\`), "the input folder"},
	}
	for _, c := range `\/:*?"<>|` {
		cases = append(cases, checktest.Case{Name: "name with " + string(c), Inputs: spoil("name", "a"+string(c)+"b"), Want: "the input name"})
	}
	for _, p := range []string{"x;echo INJECTED", "$(echo INJECTED)", "x`", "x'", "x&echo INJECTED"} {
		cases = append(cases, checktest.Case{Name: "command payload " + p, Inputs: spoil("command", p), Want: "the input command"},
			checktest.Case{Name: "start time payload " + p, Inputs: spoil("startTime", p), Want: "the input startTime"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{cur: system(daily3, backup, enabledT)}
		err := run(r, f)
		return f.calls, err
	})
}

// TestNUL: an environment variable cannot hold NUL, so the agent cannot pass one; the checks refuse it anyway.
func TestNUL(t *testing.T) {
	for _, err := range []error{checkName("name", "a\x00b", "a\x00b"), checkFolder("\\a\x00\\"), checkPath("command", "C:\\a\x00.exe", true)} {
		if err == nil {
			t.Error("NUL accepted")
		}
	}
}

// TestPayloadsStayData: a task name reaches PowerShell only in an environment variable, so a payload that
// is a valid task name is passed as written.
func TestPayloadsStayData(t *testing.T) {
	task.Out = io.Discard
	for _, p := range []string{"x;echo INJECTED", "$(Write-Output INJECTED)", "x`", "x'y", "x&echo INJECTED", "[x]", "%COMSPEC%"} {
		t.Setenv("INPUT_NAME", p)
		t.Setenv("INPUT_COMMAND", `C:\Tools\backup.exe`)
		t.Setenv("INPUT_ARGUMENTS", p)
		f := &fake{}
		if err := run(&task.Run{}, f); err != nil || len(f.calls) != 1 || !strings.HasPrefix(f.calls[0], `save \|`+p+" create=true") {
			t.Errorf("name %q: calls %q err %v", p, f.calls, err)
		}
	}
}

// FuzzInputs: any inputs either fail with no change, or succeed; nothing panics.
func FuzzInputs(f *testing.F) {
	f.Add("MinzoBackup", `\Minzo\`, `C:\Tools\backup.exe`, "/full", "weekly", "03:00", "", "Monday\nFriday", "SYSTEM", "", "highest", "true", "present")
	f.Add("MinzoBackup", `\`, `C:\Tools\backup.exe`, "", "once", "03:00", "2027-01-31", "", `CORP\svc`, "pw", "", "false", "present")
	f.Add("-x", `\..\`, `backup.exe`, "a\nb", "hourly", "24:00", "2027-13-40", "Funday", "x;echo INJECTED", "pw", "admin", "yes", "removed")
	f.Add("$(echo INJECTED)", "Minzo", `C:\a\..\b.exe`, "x`", "startup", "03:00", "", "", "$(echo INJECTED)", "", "", "", "absent")
	f.Add("a|b", `\a\\b\`, `\\?\C:\x.exe`, "", "", "", "", "Monday", "", "pw", "", "1", "")
	f.Fuzz(func(t *testing.T, name, folder, command, args, trig, startTime, startDate, days, user, password, runLevel, enabled, state string) {
		in := map[string]string{"NAME": name, "FOLDER": folder, "COMMAND": command, "ARGUMENTS": args, "TRIGGER": trig, "STARTTIME": startTime,
			"STARTDATE": startDate, "DAYSOFWEEK": days, "USER": user, "PASSWORD": password, "RUNLEVEL": runLevel, "ENABLED": enabled, "STATE": state}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold NUL")
			}
			t.Setenv("INPUT_"+k, v)
		}
		task.Out = io.Discard
		for _, checkOnly := range []bool{false, true} {
			for _, cur := range []*current{nil, system(daily3, backup, enabledT)} {
				fk := &fake{cur: cur}
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, fk)
				if err != nil && (len(fk.calls) > 0 || r.Changed) {
					t.Fatalf("error %v after changes %q", err, fk.calls)
				}
				if checkOnly && len(fk.calls) > 0 {
					t.Fatalf("checkOnly made changes %q", fk.calls)
				}
				if password != "" && err == nil && len(fk.calls) > 0 && !strings.HasSuffix(fk.calls[0], fmt.Sprintf("pw=%q", password)) {
					t.Fatalf("password not passed apart: %q", fk.calls)
				}
			}
		}
	})
}
