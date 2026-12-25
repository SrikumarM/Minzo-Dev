// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake answers Test with inState and records every call; a Set is the only changing call.
type fake struct {
	inState, reboot bool
	testErr, setErr error
	readyErr        error
	calls           []string
	reqs            []request
}

func (f *fake) Ready() error { return f.readyErr }

func (f *fake) Invoke(req request) (result, error) {
	f.calls = append(f.calls, req.Method)
	f.reqs = append(f.reqs, req)
	if req.Method == "Set" {
		if f.setErr != nil {
			return result{}, f.setErr
		}
		f.inState = true
		return result{RebootRequired: f.reboot}, nil
	}
	if f.testErr != nil {
		return result{}, f.testErr
	}
	return result{InDesiredState: f.inState}, nil
}

// changes lists the changing calls the fake saw.
func (f *fake) changes() []string {
	var out []string
	for _, c := range f.calls {
		if c != "Test" {
			out = append(out, c)
		}
	}
	return out
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

var fileInputs = map[string]string{"resource": "File", "module": "PSDesiredStateConfiguration",
	"properties": "DestinationPath=C:\\minzo-plugin-test\\a.txt\nContents=hello\nType=File"}

func TestRun(t *testing.T) {
	tests := []struct {
		name               string
		inState, checkOnly bool
		reboot             bool
		calls              string
		changed, restart   bool
	}{
		{"in the desired state", true, false, false, "Test", false, false},
		{"needs a change", false, false, false, "Test Set", true, false},
		{"needs a change and a restart", false, false, true, "Test Set", true, true},
		{"checkOnly changes nothing", false, true, false, "Test", true, false},
		{"checkOnly in the desired state", true, true, false, "Test", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var log bytes.Buffer
			task.Out = &log
			setInputs(t, fileInputs)
			f := &fake{inState: tt.inState, reboot: tt.reboot}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, " "); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
			want := fmt.Sprintf("##mz[task.setvariable variable=restartNeeded;isOutput=true]%v\n", tt.restart)
			if !strings.Contains(log.String(), want) {
				t.Errorf("log %q lacks %q", log.String(), want)
			}
			if tt.checkOnly && tt.changed && !strings.Contains(log.String(), "Would apply the DSC resource File") {
				t.Errorf("log %q lacks the Would line", log.String())
			}
		})
	}
}

// TestSecondRun: after a Set the fake is in the desired state, so the same run again changes nothing.
func TestSecondRun(t *testing.T) {
	task.Out = &bytes.Buffer{}
	setInputs(t, fileInputs)
	f := &fake{}
	for i, want := range []bool{true, false} {
		r := &task.Run{}
		if err := run(r, f); err != nil || r.Changed != want {
			t.Errorf("run %d: changed %v err %v, want %v", i+1, r.Changed, err, want)
		}
	}
	if got := strings.Join(f.calls, " "); got != "Test Set Test" {
		t.Errorf("calls %q", got)
	}
}

func TestRequest(t *testing.T) {
	task.Out = &bytes.Buffer{}
	setInputs(t, map[string]string{"resource": "Registry", "module": "PSDesiredStateConfiguration", "moduleVersion": "1.1",
		"properties": "\n  Key = HKLM:\\SOFTWARE\\Minzo  \r\n\r\nValueName=Level\nValueData:list= 5, ,6 \nForce:bool=TRUE\nHex:BOOL=false\nCount:int=-7\nBig:int=9223372036854775807\nEmpty=\nNone:list=\nText:string=a=b\n"})
	f := &fake{inState: true}
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	b, _ := encode(f.reqs[0])
	want := `{"resource":"Registry","module":"PSDesiredStateConfiguration","moduleVersion":"1.1","method":"Test","properties":[` +
		`{"name":"Key","type":"string","value":"HKLM:\\SOFTWARE\\Minzo"},{"name":"ValueName","type":"string","value":"Level"},` +
		`{"name":"ValueData","type":"list","value":["5","6"]},{"name":"Force","type":"bool","value":true},` +
		`{"name":"Hex","type":"bool","value":false},{"name":"Count","type":"int","value":"-7"},` +
		`{"name":"Big","type":"int","value":"9223372036854775807"},{"name":"Empty","type":"string","value":""},` +
		`{"name":"None","type":"list","value":[]},{"name":"Text","type":"string","value":"a=b"}]}`
	if string(b) != want {
		t.Errorf("request\n%s\nwant\n%s", b, want)
	}
	var back request
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
}

// TestSecret: a secret value is masked before any other line and is never logged in clear.
func TestSecret(t *testing.T) {
	var log bytes.Buffer
	task.Out = &log
	setInputs(t, map[string]string{"resource": "MinzoRes", "module": "MinzoModule", "checkOnly": "true",
		"properties": "Name=mzuser\nPassword=s3cr;et]x\nKeys:list=k-one,k-two", "secretProperties": "password, KEYS"})
	f := &fake{}
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	s := log.String()
	masks := "##mz[task.setsecret]" + task.Escape("s3cr;et]x") + "\n##mz[task.setsecret]k-one,k-two\n##mz[task.setsecret]k-one\n##mz[task.setsecret]k-two\n"
	if !strings.HasPrefix(s, masks) {
		t.Errorf("log does not start with the masks:\n%s", s)
	}
	rest := strings.TrimPrefix(s, masks)
	for _, v := range []string{"s3cr", "k-one", "k-two"} {
		if strings.Contains(rest, v) {
			t.Errorf("secret %q in the log after masking:\n%s", v, rest)
		}
	}
	if !strings.Contains(rest, "Password=***") || !strings.Contains(rest, "Name=mzuser") {
		t.Errorf("log %q", rest)
	}
	if f.reqs[0].Properties[1].Value != "s3cr;et]x" {
		t.Errorf("the request lost the secret: %v", f.reqs[0].Properties[1])
	}
}

func TestErrors(t *testing.T) {
	task.Out = &bytes.Buffer{}
	setInputs(t, fileInputs)
	missing := errors.New("the module X is not installed on this agent")
	for name, f := range map[string]*fake{
		"test fails": {testErr: missing},
		"set fails":  {setErr: errors.New("access denied")},
	} {
		t.Run(name, func(t *testing.T) {
			r := &task.Run{}
			err := run(r, f)
			if err == nil {
				t.Fatal("no error")
			}
			if f.testErr != nil && (!strings.Contains(err.Error(), "test the DSC resource File") || len(f.changes()) != 0) {
				t.Errorf("err %v calls %q", err, f.calls)
			}
			if f.setErr != nil && !strings.Contains(err.Error(), "apply the DSC resource File: access denied") {
				t.Errorf("err %v", err)
			}
		})
	}
}

func TestExplain(t *testing.T) {
	req := request{Module: "MinzoModule", ModuleVersion: "2.0"}
	for _, c := range []struct {
		code int
		msg  string
		want string
	}{
		{exitNoDsc, "", "Invoke-DscResource is not available on this agent"},
		{exitNoModule, "", "the module MinzoModule 2.0 is not installed on this agent"},
		{1, "The term 'x' is not recognized", "The term 'x' is not recognized"},
		{1, "", "exited with code 1"},
		{1, "#< CLIXML\r\nThe client cannot connect. See the WS-Management docs.", "The client cannot connect. See the WS-Management docs.; Invoke-DscResource needs the WinRM service"},
		{1, "#< CLIXML\r\n<Objs Version=\"1.1.0.1\"><S S=\"Error\">The client cannot connect to the destination specified in the request. Consult the WS-Management service docs._x000D__x000A_</S></Objs>",
			"The client cannot connect to the destination specified in the request. Consult the WS-Management service docs.; Invoke-DscResource needs the WinRM service: run winrm quickconfig"},
	} {
		if err := explain(c.code, c.msg, req); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("explain(%d, %q) = %v, want %q", c.code, c.msg, err, c.want)
		}
	}
	if err := explain(exitNoModule, "", request{Module: "M"}); err.Error() != "the module M is not installed on this agent; install it first, for example with Install-Module" {
		t.Errorf("no version: %v", err)
	}
}

func TestTooLong(t *testing.T) {
	task.Out = &bytes.Buffer{}
	setInputs(t, map[string]string{"resource": "File", "module": "M", "properties": "Contents=" + strings.Repeat("<", maxRequest)})
	f := &fake{}
	if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), "the input properties is too long") || len(f.calls) != 0 {
		t.Errorf("err %v calls %q", err, f.calls)
	}
}

func TestPlainErrors(t *testing.T) {
	if got := plainErrors("#< CLIXML\r\nThe client cannot connect."); got != "The client cannot connect." {
		t.Errorf("%q", got)
	}
	if got := plainErrors("plain text"); got != "plain text" {
		t.Errorf("%q", got)
	}
}

// TestNotReady: an agent that is not an administrator fails before the Set, so the step reports no change;
// checkOnly still reports it.
func TestNotReady(t *testing.T) {
	task.Out = &bytes.Buffer{}
	setInputs(t, fileInputs)
	notAdmin := errors.New("applying a DSC resource needs an agent running as administrator")
	f := &fake{readyErr: notAdmin}
	r := &task.Run{}
	if err := run(r, f); !errors.Is(err, notAdmin) || !strings.Contains(err.Error(), "apply the DSC resource File") || r.Changed || len(f.changes()) > 0 {
		t.Errorf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, f); err != nil || !r.Changed {
		t.Errorf("checkOnly: err %v, changed %v", err, r.Changed)
	}
}
