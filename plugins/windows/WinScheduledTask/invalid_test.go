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

// trig spoils the valid inputs with the triggers input in place of the single trigger.
func trig(triggers string) map[string]string {
	return spoil("trigger", "", "startTime", "", "daysOfWeek", "", "triggers", triggers)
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

		{"actions not yaml", spoil("command", "", "actions", "[{"), "the input actions"},
		{"actions a mapping", spoil("command", "", "actions", "path: C:\\x.exe"), "the input actions"},
		{"actions a word", spoil("command", "", "actions", "INJECTED"), "the input actions"},
		{"actions empty list", spoil("command", "", "actions", "[]"), "the input actions"},
		{"actions item not a mapping", spoil("command", "", "actions", "- C:\\x.exe"), "the input actions"},
		{"actions unknown key", spoil("command", "", "actions", `[{"path": "C:/x.exe", "args": "/a"}]`), "the input actions"},
		{"actions key twice", spoil("command", "", "actions", `[{"path": "C:/x.exe", "Path": "C:/y.exe"}]`), "the input actions"},
		{"actions without path", spoil("command", "", "actions", `[{"arguments": "/a"}]`), "the input actions"},
		{"actions null path", spoil("command", "", "actions", `[{"path": null}]`), "the input actions"},
		{"actions path a list", spoil("command", "", "actions", `[{"path": ["C:/x.exe"]}]`), "the input actions"},
		{"actions relative path", spoil("command", "", "actions", `[{"path": "x.exe"}]`), "the input actions"},
		{"actions path dot dot", spoil("command", "", "actions", `[{"path": "C:/a/../cmd.exe"}]`), "the input actions"},
		{"actions path payload", spoil("command", "", "actions", `[{"path": "x;echo INJECTED"}]`), "the input actions"},
		{"actions path dash", spoil("command", "", "actions", `[{"path": "-x"}]`), "the input actions"},
		{"actions arguments new line", spoil("command", "", "actions", `[{"path": "C:/x.exe", "arguments": "a\nb"}]`), "the input actions"},
		{"actions folder relative", spoil("command", "", "actions", `[{"path": "C:/x.exe", "working_directory": "tmp"}]`), "the input actions"},
		{"actions too many", spoil("command", "", "actions", strings.Repeat("- path: C:\\x.exe\n", 33)), "the input actions"},
		{"actions too deep", spoil("command", "", "actions", strings.Repeat("[", 200)), "the input actions"},
		{"actions with command", spoil("actions", `[{"path": "C:/x.exe"}]`), "actions"},
		{"actions with arguments", spoil("command", "", "arguments", "/a", "actions", `[{"path": "C:/x.exe"}]`), "the input arguments"},

		{"triggers with trigger", spoil("triggers", `[{"type": "boot"}]`), "triggers"},
		{"triggers with a start time", spoil("trigger", "", "daysOfWeek", "", "triggers", `[{"type": "boot"}]`), "the input startTime"},
		{"triggers not yaml", trig(`[{"type": "boot"`), "the input triggers"},
		{"triggers a mapping", trig(`{"type": "boot"}`), "the input triggers"},
		{"triggers item a list", trig(`[["boot"]]`), "the input triggers"},
		{"triggers without type", trig(`[{"delay": "PT1M"}]`), "the input triggers"},
		{"triggers type unknown", trig(`[{"type": "hourly"}]`), "the input triggers"},
		{"triggers type payload", trig(`[{"type": "$(echo INJECTED)"}]`), "the input triggers"},
		{"triggers unknown key", trig(`[{"type": "boot", "when": "now"}]`), "the input triggers"},
		{"triggers key of another type", trig(`[{"type": "daily", "start_boundary": "2027-01-01T03:00:00", "days_of_week": "monday"}]`), "the input triggers"},
		{"triggers delay on time", trig(`[{"type": "time", "start_boundary": "2027-01-01T03:00:00", "delay": "PT1M"}]`), "the input triggers"},
		{"triggers random delay on boot", trig(`[{"type": "boot", "random_delay": "PT1M"}]`), "the input triggers"},
		{"triggers daily without start", trig(`[{"type": "daily"}]`), "the input triggers"},
		{"triggers start a word", trig(`[{"type": "time", "start_boundary": "tomorrow"}]`), "the input triggers"},
		{"triggers start month 13", trig(`[{"type": "time", "start_boundary": "2027-13-01T00:00:00"}]`), "the input triggers"},
		{"triggers start without time", trig(`[{"type": "time", "start_boundary": "2027-01-01"}]`), "the input triggers"},
		{"triggers start payload", trig(`[{"type": "time", "start_boundary": "x;echo INJECTED"}]`), "the input triggers"},
		{"triggers end before start", trig(`[{"type": "time", "start_boundary": "2027-01-02T00:00:00", "end_boundary": "2027-01-01T00:00:00"}]`), "the input triggers"},
		{"triggers duration word", trig(`[{"type": "boot", "delay": "5 minutes"}]`), "the input triggers"},
		{"triggers duration PT", trig(`[{"type": "boot", "delay": "PT"}]`), "the input triggers"},
		{"triggers duration negative", trig(`[{"type": "boot", "delay": "-PT1M"}]`), "the input triggers"},
		{"triggers duration a number", trig(`[{"type": "boot", "execution_time_limit": 60}]`), "the input triggers"},
		{"triggers enabled yes", trig(`[{"type": "boot", "enabled": "yes"}]`), "the input triggers"},
		{"triggers enabled 1", trig(`[{"type": "boot", "enabled": 1}]`), "the input triggers"},
		{"triggers event without subscription", trig(`[{"type": "event"}]`), "the input triggers"},
		{"triggers subscription not xml", trig(`[{"type": "event", "subscription": "x;echo INJECTED"}]`), "the input triggers"},
		{"triggers subscription broken xml", trig(`[{"type": "event", "subscription": "<QueryList><Query>"}]`), "the input triggers"},
		{"triggers subscription a control character", trig(`[{"type": "event", "subscription": "<QueryList>\u0007</QueryList>"}]`), "the input triggers"},
		{"triggers subscription a list", trig(`[{"type": "event", "subscription": ["<a/>"]}]`), "the input triggers"},
		{"triggers days interval 0", trig(`[{"type": "daily", "start_boundary": "2027-01-01T03:00:00", "days_interval": 0}]`), "the input triggers"},
		{"triggers days interval negative", trig(`[{"type": "daily", "start_boundary": "2027-01-01T03:00:00", "days_interval": -1}]`), "the input triggers"},
		{"triggers days interval word", trig(`[{"type": "daily", "start_boundary": "2027-01-01T03:00:00", "days_interval": "abc"}]`), "the input triggers"},
		{"triggers days interval huge", trig(`[{"type": "daily", "start_boundary": "2027-01-01T03:00:00", "days_interval": 99999999999999999}]`), "the input triggers"},
		{"triggers days interval a fraction", trig(`[{"type": "daily", "start_boundary": "2027-01-01T03:00:00", "days_interval": 1.5}]`), "the input triggers"},
		{"triggers weeks interval 53", trig(`[{"type": "weekly", "start_boundary": "2027-01-01T03:00:00", "days_of_week": "monday", "weeks_interval": 53}]`), "the input triggers"},
		{"triggers weekly without days", trig(`[{"type": "weekly", "start_boundary": "2027-01-01T03:00:00"}]`), "the input triggers"},
		{"triggers weekly day unknown", trig(`[{"type": "weekly", "start_boundary": "2027-01-01T03:00:00", "days_of_week": "monday,funday"}]`), "the input triggers"},
		{"triggers weekly day a number", trig(`[{"type": "weekly", "start_boundary": "2027-01-01T03:00:00", "days_of_week": [1]}]`), "the input triggers"},
		{"triggers monthly without days", trig(`[{"type": "monthly", "start_boundary": "2027-01-01T03:00:00"}]`), "the input triggers"},
		{"triggers monthly day 32", trig(`[{"type": "monthly", "start_boundary": "2027-01-01T03:00:00", "days_of_month": "32"}]`), "the input triggers"},
		{"triggers monthly day 0", trig(`[{"type": "monthly", "start_boundary": "2027-01-01T03:00:00", "days_of_month": [0]}]`), "the input triggers"},
		{"triggers monthly month unknown", trig(`[{"type": "monthly", "start_boundary": "2027-01-01T03:00:00", "days_of_month": 1, "months_of_year": "smarch"}]`), "the input triggers"},
		{"triggers monthly last day yes", trig(`[{"type": "monthly", "start_boundary": "2027-01-01T03:00:00", "run_on_last_day_of_month": "yes"}]`), "the input triggers"},
		{"triggers monthlydow without weeks", trig(`[{"type": "monthlydow", "start_boundary": "2027-01-01T03:00:00", "days_of_week": "monday"}]`), "the input triggers"},
		{"triggers monthlydow without days", trig(`[{"type": "monthlydow", "start_boundary": "2027-01-01T03:00:00", "weeks_of_month": 1}]`), "the input triggers"},
		{"triggers monthlydow week 5", trig(`[{"type": "monthlydow", "start_boundary": "2027-01-01T03:00:00", "days_of_week": "monday", "weeks_of_month": "5"}]`), "the input triggers"},
		{"triggers session without state", trig(`[{"type": "session_state_change"}]`), "the input triggers"},
		{"triggers session state unknown", trig(`[{"type": "session_state_change", "state_change": "logoff"}]`), "the input triggers"},
		{"triggers user payload", trig(`[{"type": "logon", "user_id": "x;echo INJECTED"}]`), "the input triggers"},
		{"triggers user dash", trig(`[{"type": "logon", "user_id": "-x"}]`), "the input triggers"},
		{"triggers user new line", trig(`[{"type": "logon", "user_id": "a\nb"}]`), "the input triggers"},
		{"triggers repetition a word", trig(`[{"type": "boot", "repetition": "PT5M"}]`), "the input triggers"},
		{"triggers repetition without interval", trig(`[{"type": "boot", "repetition": {"duration": "P1D"}}]`), "the input triggers"},
		{"triggers repetition interval too short", trig(`[{"type": "boot", "repetition": {"interval": "PT30S"}}]`), "the input triggers"},
		{"triggers repetition interval too long", trig(`[{"type": "boot", "repetition": {"interval": "P32D"}}]`), "the input triggers"},
		{"triggers repetition shorter than interval", trig(`[{"type": "boot", "repetition": {"interval": "PT1H", "duration": "PT5M"}}]`), "the input triggers"},
		{"triggers repetition unknown key", trig(`[{"type": "boot", "repetition": {"interval": "PT5M", "every": "x"}}]`), "the input triggers"},
		{"triggers repetition stop yes", trig(`[{"type": "boot", "repetition": {"interval": "PT5M", "stop_at_duration_end": "yes"}}]`), "the input triggers"},
		{"triggers too many", trig(strings.Repeat("- type: boot\n", 49)), "the input triggers"},

		{"logon type unknown", spoil("logonType", "batch"), "the input logonType"},
		{"logon type group without group", spoil("logonType", "group"), "the input logonType"},
		{"logon type s4u for system", spoil("logonType", "s4u"), "the input logonType"},
		{"logon type service account for an account", spoil("user", `CORP\svc`, "logonType", "service_account"), "the input logonType"},
		{"logon type without user", spoil("user", "", "logonType", "password", "password", "pw"), "the input logonType"},
		{"logon type password without password", spoil("user", `CORP\svc`, "logonType", "password"), "the input password"},
		{"s4u with a password", spoil("user", `CORP\svc`, "logonType", "s4u", "password", "pw"), "the input password"},
		{"interactive token with a password", spoil("user", `CORP\svc`, "logonType", "interactive_token", "password", "pw"), "the input password"},
		{"group with an account", spoil("user", `CORP\svc`, "password", "pw", "group", "Users"), "the input group"},
		{"group with logon type password", spoil("group", "Users", "logonType", "password"), "the input logonType"},
		{"group with a password", spoil("group", "Users", "password", "pw"), "the input password"},
		{"group payload", spoil("group", "x;echo INJECTED"), "the input group"},
		{"group subexpression", spoil("group", "$(echo INJECTED)"), "the input group"},
		{"group dash", spoil("group", "-x"), "the input group"},
		{"group new line", spoil("group", "a\nb"), "the input group"},
		{"group a service account", spoil("group", "SYSTEM"), "the input group"},
		{"update password yes", spoil("updatePassword", "yes"), "the input updatePassword"},
		{"update password without password", spoil("updatePassword", "true"), "the input updatePassword"},
		{"display name new line", spoil("displayName", "a\nb"), "the input displayName"},

		{"priority 11", spoil("priority", "11"), "the input priority"},
		{"priority negative", spoil("priority", "-1"), "the input priority"},
		{"priority word", spoil("priority", "abc"), "the input priority"},
		{"priority huge", spoil("priority", "99999999999999999999"), "the input priority"},
		{"multiple instances 4", spoil("multipleInstances", "4"), "the input multipleInstances"},
		{"compatibility 7", spoil("compatibility", "7"), "the input compatibility"},
		{"restart count 1000", spoil("restartCount", "1000"), "the input restartCount"},
		{"restart count a fraction", spoil("restartCount", "1.5"), "the input restartCount"},
		{"restart interval too short", spoil("restartInterval", "PT30S"), "the input restartInterval"},
		{"restart interval too long", spoil("restartInterval", "P32D"), "the input restartInterval"},
		{"execution limit word", spoil("executionTimeLimit", "72h"), "the input executionTimeLimit"},
		{"execution limit PT", spoil("executionTimeLimit", "PT"), "the input executionTimeLimit"},
		{"execution limit payload", spoil("executionTimeLimit", "$(echo INJECTED)"), "the input executionTimeLimit"},
		{"delete expired never", spoil("deleteExpiredTaskAfter", "never"), "the input deleteExpiredTaskAfter"},
		{"date a word", spoil("date", "yesterday"), "the input date"},
		{"date without time", spoil("date", "2027-01-01"), "the input date"},
		{"date new line", spoil("date", "2027-01-01T00:00:00\nx"), "the input date"},
		{"author new line", spoil("author", "a\nb"), "the input author"},
		{"source new line", spoil("source", "a\nb"), "the input source"},
		{"version new line", spoil("version", "a\nb"), "the input version"},
		{"absent with bad triggers", spoil("state", "absent", "trigger", "", "startTime", "", "daysOfWeek", "", "triggers", "[{"), "the input triggers"},
		{"absent with a bad priority", spoil("state", "absent", "priority", "11"), "the input priority"},
	}
	for _, o := range settingOptions {
		if o.kind == 'b' {
			cases = append(cases, checktest.Case{Name: o.input + " yes", Inputs: spoil(o.input, "yes"), Want: "the input " + o.input})
		}
	}
	for _, c := range `\/:*?"<>|` {
		cases = append(cases, checktest.Case{Name: "name with " + string(c), Inputs: spoil("name", "a"+string(c)+"b"), Want: "the input name"})
	}
	for _, p := range []string{"x;echo INJECTED", "$(echo INJECTED)", "x`", "x'", "x&echo INJECTED"} {
		cases = append(cases, checktest.Case{Name: "command payload " + p, Inputs: spoil("command", p), Want: "the input command"},
			checktest.Case{Name: "start time payload " + p, Inputs: spoil("startTime", p), Want: "the input startTime"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{cur: system(ts(daily3), as(backup), true)}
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
	f.Add("MinzoBackup", `\Minzo\`, `C:\Tools\backup.exe`, "/full", "weekly", "03:00", "", "Monday\nFriday", "SYSTEM", "", "highest", "true", "present", "", "", "", "", "7", "PT1H")
	f.Add("MinzoBackup", `\`, `C:\Tools\backup.exe`, "", "once", "03:00", "2027-01-31", "", `CORP\svc`, "pw", "", "false", "present", "", "", "s4u", "", "", "")
	f.Add("-x", `\..\`, `backup.exe`, "a\nb", "hourly", "24:00", "2027-13-40", "Funday", "x;echo INJECTED", "pw", "admin", "yes", "removed", "[{", "[{", "batch", "-x", "11", "72h")
	f.Add("$(echo INJECTED)", "Minzo", `C:\a\..\b.exe`, "x`", "startup", "03:00", "", "", "$(echo INJECTED)", "", "", "", "absent", "- C:\\x.exe", "{type: boot}", "group", "", "-1", "PT")
	f.Add("a|b", `\a\\b\`, `\\?\C:\x.exe`, "", "", "", "", "Monday", "", "pw", "", "1", "", strings.Repeat("[", 100), strings.Repeat("- ", 100), "", "Users", "", "")
	f.Add("MinzoTest", `\MinzoTest\`, "", "", "", "", "", "", "", "", "", "", "", "- path: C:\\x.exe\n  arguments: /a\n",
		"- type: monthlydow\n  start_boundary: 2027-01-01T03:00:00\n  days_of_week: [monday]\n  run_on_last_week_of_month: true\n- type: event\n  subscription: <QueryList/>\n",
		"", "Users", "0", "P1D")
	f.Add("MinzoTest", `\MinzoTest\`, "", "", "", "", "", "", "bob", "pw", "", "", "", `[{"path": "C:/x.exe", "path": "C:/y.exe"}]`,
		`[{"type": "time", "start_boundary": "2027-01-01T03:00:00", "repetition": {"interval": "PT1M", "duration": "PT30S"}}]`, "interactive_token_or_password", "", "10", "PT0S")
	f.Fuzz(func(t *testing.T, name, folder, command, args, trig, startTime, startDate, days, user, password, runLevel, enabled, state,
		actions, triggers, logonType, group, priority, limit string) {
		in := map[string]string{"NAME": name, "FOLDER": folder, "COMMAND": command, "ARGUMENTS": args, "TRIGGER": trig, "STARTTIME": startTime,
			"STARTDATE": startDate, "DAYSOFWEEK": days, "USER": user, "PASSWORD": password, "RUNLEVEL": runLevel, "ENABLED": enabled, "STATE": state,
			"ACTIONS": actions, "TRIGGERS": triggers, "LOGONTYPE": logonType, "GROUP": group, "PRIORITY": priority, "EXECUTIONTIMELIMIT": limit}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold NUL")
			}
			t.Setenv("INPUT_"+k, v)
		}
		task.Out = io.Discard
		for _, checkOnly := range []bool{false, true} {
			for _, cur := range []*current{nil, system(ts(daily3), as(backup), true)} {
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
