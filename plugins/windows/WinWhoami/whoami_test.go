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

	"minzo.dev/plugins/internal/task"
)

type fake struct {
	t   token
	err error
}

func (f fake) Token() (token, error) { return f.t, f.err }

func sample() token {
	return token{
		User: account{"S-1-5-21-1-2-3-1001", "mzagent", "MINZO-PC", 1},
		Groups: []group{
			{account{"S-1-5-32-544", "Administrators", "BUILTIN", 4}, 0xF},
			{account{"S-1-5-5-0-12345", "", "", 0}, 0xC0000007},
			{account{"S-1-5-114", "Local account and member of Administrators group", "NT AUTHORITY", 5}, 0x10},
		},
		Privileges: []privilege{{"SeChangeNotifyPrivilege", 3}, {"SeDebugPrivilege", 2}, {"SeBackupPrivilege", 0}},
		Label:      account{"S-1-16-12288", "High Mandatory Level", "Mandatory Label", 10},
		LogonID:    0x3e7, TokenType: 1, ImpersonationLevel: 0, Elevated: true, ElevationType: 2,
		Session: &session{UserName: "mzagent", LogonDomain: "MINZO-PC", AuthPackage: "NTLM", LogonServer: "MINZO-PC",
			LogonType: 5, Session: 0, LogonTime: 134100000000000000},
		Rights: []string{"SeServiceLogonRight"},
	}
}

func capture(t *testing.T, f fake) (error, map[string]string, string, map[string]any) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = os.Stdout }()
	err := run(f)
	outs, logs := map[string]string{}, ""
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[k] = strings.ReplaceAll(v, "%5D", "]")
		} else if line != "" {
			logs += line + "\n"
		}
	}
	var res map[string]any
	if b, rerr := os.ReadFile(outs["resultFile"]); rerr == nil {
		json.Unmarshal(b, &res)
	}
	return err, outs, logs, res
}

func TestWhoami(t *testing.T) {
	err, outs, _, res := capture(t, fake{t: sample()})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"user": `MINZO-PC\mzagent`, "sid": "S-1-5-21-1-2-3-1001", "integrityLevel": "high",
		"elevated": "true", "logonType": "service"}
	for k, v := range want {
		if outs[k] != v {
			t.Errorf("output %s = %q, want %q", k, outs[k], v)
		}
	}
	if acc := res["account"].(map[string]any); acc["type"] != "user" || acc["name"] != "mzagent" {
		t.Errorf("account %v", acc)
	}
	groups := res["groups"].([]any)
	if a := groups[0].(map[string]any)["attributes"]; !reflect.DeepEqual(a, []any{"mandatory", "enabledByDefault", "enabled", "owner"}) {
		t.Errorf("Administrators attributes %v", a)
	}
	logon := groups[1].(map[string]any)
	if logon["sid"] != "S-1-5-5-0-12345" || logon["name"] != "" || !reflect.DeepEqual(logon["attributes"], []any{"mandatory", "enabledByDefault", "enabled", "logonId"}) {
		t.Errorf("logon SID group %v", logon)
	}
	privs := res["privileges"].(map[string]any)
	if privs["SeChangeNotifyPrivilege"] != "enabled-by-default" || privs["SeDebugPrivilege"] != "enabled" || privs["SeBackupPrivilege"] != "disabled" {
		t.Errorf("privileges %v", privs)
	}
	if res["logonTime"] != "2025-12-12T08:00:00Z" || res["tokenType"] != "primary" || res["logonId"] != "0x3e7" || res["elevationType"] != "full" {
		t.Errorf("result %v", res)
	}
	if _, ok := res["impersonationLevel"]; ok {
		t.Error("a primary token has no impersonation level")
	}
	if r := res["rights"].([]any); len(r) != 1 {
		t.Errorf("rights %v", r)
	}
}

func TestPartsLeftOut(t *testing.T) {
	tk := sample()
	tk.Session, tk.SessionErr = nil, errors.New("Access is denied.")
	tk.Rights, tk.RightsErr = nil, errors.New("Access is denied.")
	tk.User = account{SID: "S-1-5-21-9"}
	tk.Label = account{SID: "S-1-16-8192"}
	tk.TokenType, tk.ImpersonationLevel = 2, 2
	err, outs, logs, res := capture(t, fake{t: tk})
	if err != nil {
		t.Fatal(err)
	}
	if outs["user"] != "S-1-5-21-9" || outs["logonType"] != "" || outs["integrityLevel"] != "medium" {
		t.Errorf("outputs %v", outs)
	}
	if !strings.Contains(logs, "type=warning]The logon session is left out") || !strings.Contains(logs, "needs an agent running as administrator") {
		t.Errorf("logs %q", logs)
	}
	if _, ok := res["rights"]; ok || res["impersonationLevel"] != "impersonation" {
		t.Errorf("result %v", res)
	}
}

func TestTokenError(t *testing.T) {
	err, outs, _, _ := capture(t, fake{err: errors.New("Access is denied.")})
	if err == nil || !strings.Contains(err.Error(), "process token") || len(outs) != 0 {
		t.Fatalf("err %v, outputs %v", err, outs)
	}
}

func TestNames(t *testing.T) {
	if integrity("S-1-16-99") != "99" || integrity("S-1-5-18") != "" || integrity("S-1-16-16384") != "system" {
		t.Error("integrity")
	}
	if !reflect.DeepEqual(attrs(0x100), []string{"0x100"}) || len(attrs(0)) != 0 {
		t.Error("attrs")
	}
	if named(logonTypes, 99) != "99" || filetime(0) != "" {
		t.Error("named or filetime")
	}
	if qualified(account{SID: "S", Name: "SYSTEM"}) != "SYSTEM" {
		t.Error("qualified")
	}
}
