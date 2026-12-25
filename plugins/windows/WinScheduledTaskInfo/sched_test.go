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

// sample is a task as the read script returns it, decoded from JSON as Read does.
const sample = `{"folderExists":true,"taskNames":["MinzoTestB","minzoTestA"],"task":{
 "actions":[{"Type":0,"Path":"C:\\Windows\\System32\\cmd.exe","Arguments":"/c exit 0","Id":null}],
 "triggers":[{"Type":2,"StartBoundary":"2027-01-01T03:30:00","DaysInterval":1,"Repetition":{"Interval":"","Duration":""}},{"Type":10,"Enabled":true}],
 "principal":{"UserId":"SYSTEM","GroupId":"","LogonType":5,"RunLevel":1,"DisplayName":"","Id":"Author"},
 "registrationInfo":{"Author":"mztest","Description":"a test task","URI":"\\Minzo\\MinzoTestB"},
 "settings":{"Enabled":true,"DisallowStartIfOnBatteries":false,"IdleSettings":{"StopOnIdleEnd":true},"NetworkSettings":{"Name":""},"MaintenanceSettings":{}},
 "state":{"Name":"MinzoTestB","Path":"\\Minzo\\MinzoTestB","State":3,"Enabled":true,"LastRunTime":"1999-11-30T00:00:00.0000000","LastTaskResult":267011,"NextRunTime":"2027-01-01T03:30:00.0000000+00:00","NumberOfMissedRuns":0}}}`

type fake struct {
	f     folder
	err   error
	calls []string
}

func (fk *fake) Read(folder, name string) (folder, error) {
	fk.calls = append(fk.calls, "Read "+folder+" "+name)
	f := fk.f
	if name == "" {
		f.Task = nil
	}
	return f, fk.err
}

func newFake(t *testing.T) *fake {
	var f folder
	if err := json.Unmarshal([]byte(sample), &f); err != nil {
		t.Fatal(err)
	}
	return &fake{f: f}
}

var unescape = strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")

func runWith(t *testing.T, f *fake, inputs map[string]string) (map[string]string, string, map[string]any, error) {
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
	var res map[string]any
	if p := outs["resultFile"]; p != "" {
		b, rerr := os.ReadFile(p)
		if rerr != nil || json.Unmarshal(b, &res) != nil {
			t.Fatalf("result file %s: %v", p, rerr)
		}
	}
	return outs, out.String(), res, err
}

func TestTask(t *testing.T) {
	fk := newFake(t)
	outs, log, res, err := runWith(t, fk, map[string]string{"path": `\Minzo\`, "name": "MinzoTestB"})
	if err != nil {
		t.Fatal(err)
	}
	if fk.calls[0] != `Read \Minzo MinzoTestB` {
		t.Fatalf("calls %q", fk.calls)
	}
	if outs["folderExists"] != "true" || outs["folderTaskCount"] != "2" || outs["taskExists"] != "true" || outs["json"] == "" {
		t.Fatalf("outputs %v", outs)
	}
	if !strings.Contains(log, `The folder \Minzo holds 2 tasks`) || !strings.Contains(log, "The task MinzoTestB exists") {
		t.Fatalf("log %q", log)
	}
	b, _ := json.Marshal(res["folderTaskNames"])
	if string(b) != `["minzoTestA","MinzoTestB"]` {
		t.Fatalf("names %s", b)
	}
	st := res["state"].(map[string]any)
	if st["status"] != "ready" || st["lastTaskResult"] != 267011.0 || st["nextRunTime"] != "2027-01-01T03:30:00.0000000+00:00" || st["state"] != nil {
		t.Fatalf("state %v", st)
	}
	p := res["principal"].(map[string]any)
	if p["logonType"] != "service_account" || p["runLevel"] != "highest" || p["userId"] != "SYSTEM" || p["id"] != "Author" {
		t.Fatalf("principal %v", p)
	}
	a := res["actions"].([]any)[0].(map[string]any)
	if a["type"] != "exec" || a["path"] != `C:\Windows\System32\cmd.exe` || a["arguments"] != "/c exit 0" {
		t.Fatalf("action %v", a)
	}
	tr := res["triggers"].([]any)
	if tr[0].(map[string]any)["type"] != "daily" || tr[1].(map[string]any)["type"] != 10.0 {
		t.Fatalf("triggers %v", tr)
	}
	if tr[0].(map[string]any)["repetition"].(map[string]any)["interval"] != "" {
		t.Fatalf("repetition %v", tr[0])
	}
	s := res["settings"].(map[string]any)
	if s["disallowStartIfOnBatteries"] != false || s["idleSettings"].(map[string]any)["stopOnIdleEnd"] != true {
		t.Fatalf("settings %v", s)
	}
	if res["registrationInfo"].(map[string]any)["uri"] != `\Minzo\MinzoTestB` {
		t.Fatalf("registrationInfo %v", res["registrationInfo"])
	}
}

func TestFolderOnly(t *testing.T) {
	fk := newFake(t)
	outs, _, res, err := runWith(t, fk, nil)
	if err != nil || fk.calls[0] != `Read \ ` {
		t.Fatal(fk.calls, err)
	}
	if _, ok := outs["taskExists"]; ok || res["actions"] != nil {
		t.Fatalf("no name, yet task parts: %v %v", outs, res)
	}
	for _, p := range []string{`\Minzo`, `\Minzo\`} {
		fk = newFake(t)
		if _, _, _, err := runWith(t, fk, map[string]string{"path": p}); err != nil || fk.calls[0] != `Read \Minzo ` {
			t.Errorf("%q: %q %v", p, fk.calls, err)
		}
	}
}

func TestMissing(t *testing.T) {
	fk := &fake{f: folder{}}
	outs, log, res, err := runWith(t, fk, map[string]string{"path": `\MinzoGone`, "name": "MinzoTestB"})
	if err != nil || outs["folderExists"] != "false" || outs["folderTaskCount"] != "0" || outs["taskExists"] != "false" {
		t.Fatal(outs, err)
	}
	if b, _ := json.Marshal(res["folderTaskNames"]); string(b) != "[]" || !strings.Contains(log, "does not exist") {
		t.Fatalf("names %s log %q", b, log)
	}
	fk = newFake(t)
	fk.f.Task = nil
	outs, _, _, _ = runWith(t, fk, map[string]string{"name": "MinzoNoSuchTask"})
	if outs["folderExists"] != "true" || outs["taskExists"] != "false" {
		t.Fatal(outs)
	}
}

func TestReadError(t *testing.T) {
	outs, _, _, err := runWith(t, &fake{err: errors.New("Access is denied. (Exception from HRESULT: 0x80070005 (E_ACCESSDENIED))")}, map[string]string{"path": `\Microsoft`})
	if err == nil || !strings.Contains(err.Error(), `read the Task Scheduler folder \Microsoft: Access is denied`) || len(outs) != 0 {
		t.Fatal(err, outs)
	}
}

func TestCamel(t *testing.T) {
	got, _ := json.Marshal(camel(map[string]any{"": 1, "ÄBC": []any{map[string]any{"X": nil}}, "a": "B", "URIPath": 2}))
	if string(got) != `{"":1,"a":"B","uriPath":2,"äbc":[{"x":null}]}` {
		t.Fatal(string(got))
	}
}
