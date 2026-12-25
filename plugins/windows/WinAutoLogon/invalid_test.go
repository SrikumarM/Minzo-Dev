// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

func invalidCases() []checktest.Case {
	cases := []checktest.Case{
		{"username missing", map[string]string{}, "the input username is required"},
		{"username empty", map[string]string{"username": ""}, "the input username is required"},
		{"username spaces", map[string]string{"username": "   "}, "the input username is required"},
		{"username newline only", map[string]string{"username": "\n"}, "the input username is required"},
		{"username only a password", map[string]string{"password": pw}, "the input username is required"},
		{"state unknown", map[string]string{"state": "on", "username": "kiosk"}, "the input state"},
		{"state true", map[string]string{"state": "true", "username": "kiosk"}, "the input state"},
		{"absent with a username", map[string]string{"state": "absent", "username": "kiosk"}, "only with the state present"},
		{"absent with a password", map[string]string{"state": "absent", "password": pw}, "only with the state present"},
		{"absent with a count", map[string]string{"state": "absent", "logonCount": "1"}, "only with the state present"},
		{"count abc", map[string]string{"username": "kiosk", "logonCount": "abc"}, "the input logonCount"},
		{"count -1", map[string]string{"username": "kiosk", "logonCount": "-1"}, "the input logonCount"},
		{"count huge", map[string]string{"username": "kiosk", "logonCount": "4294967296"}, "the input logonCount"},
		{"count past int64", map[string]string{"username": "kiosk", "logonCount": "99999999999999999999999"}, "the input logonCount"},
		{"count float", map[string]string{"username": "kiosk", "logonCount": "1.5"}, "the input logonCount"},
		{"count hex", map[string]string{"username": "kiosk", "logonCount": "0x10"}, "the input logonCount"},
		{"username inner newline", map[string]string{"username": "kiosk\nx"}, "the input username"},
		{"username tab", map[string]string{"username": "kio\tsk"}, "the input username"},
		{"username too long", map[string]string{"username": strings.Repeat("a", 105)}, "the input username"},
		{"username only dots", map[string]string{"username": "..."}, "the input username"},
		{"username two backslashes", map[string]string{"username": `A\B\c`}, "the input username"},
		{"username empty user part", map[string]string{"username": `CONTOSO\`}, "the input username"},
		{"username empty domain part", map[string]string{"username": `\kiosk`}, "the input username"},
		{"username UNC", map[string]string{"username": `\\server\share`}, "the input username"},
		{"username bad domain", map[string]string{"username": `CON TOSO\kiosk`}, "the input username"},
		{"username domain starting -", map[string]string{"username": `-x\kiosk`}, "the input username"},
		{"username UPN no dot", map[string]string{"username": "kiosk@contoso"}, "the input username"},
		{"username UPN two at", map[string]string{"username": "a@b@c.com"}, "the input username"},
		{"username UPN empty", map[string]string{"username": "@contoso.com"}, "the input username"},
		{"username path", map[string]string{"username": `C:\Windows`}, "the input username"},
		{"username dot dot", map[string]string{"username": `..\..\x`}, "the input username"},
		{"username slash", map[string]string{"username": "a/b"}, "the input username"},
		{"username shell", map[string]string{"username": "x;echo INJECTED"}, "the input username"},
		{"username pipe", map[string]string{"username": "x|y"}, "the input username"},
		{"username quote", map[string]string{"username": `x"y`}, "the input username"},
		{"username logging command", map[string]string{"username": "##mz[task.complete result=Succeeded]"}, "the input username"},
		{"password newline", map[string]string{"username": "kiosk", "password": "abc\ndef"}, "the input password"},
		{"password tab", map[string]string{"username": "kiosk", "password": "abc\tdef"}, "the input password"},
		{"password too long", map[string]string{"username": "kiosk", "password": strings.Repeat("p", 257)}, "the input password has 257"},
		{"checkOnly-style bad state with a password", map[string]string{"state": "maybe", "password": "abc\ndef"}, "the input state"},
	}
	for _, p := range checktest.Injections {
		if strings.ContainsAny(p, accountRefuses) {
			cases = append(cases, checktest.Case{Name: "username " + p, Inputs: map[string]string{"username": p}, Want: "the input username"})
		}
	}
	return cases
}

// accountRefuses are the characters Windows refuses in an account name.
const accountRefuses = `/[]:|<>+=;?*,"`

// TestInjectionIsText: markers Windows allows in an account name are stored as written; no value is ever run.
func TestInjectionIsText(t *testing.T) {
	task.Out = io.Discard
	for _, p := range checktest.Injections {
		if strings.ContainsAny(p, accountRefuses) {
			continue
		}
		t.Setenv("INPUT_USERNAME", p)
		f := onFake()
		if err := run(&task.Run{}, f.open); err != nil || f.vals[vUser] != p {
			t.Errorf("%q: err %v, stored %q", p, err, f.vals[vUser])
		}
	}
}

// TestInvalidInputs: a bad input fails before the settings are read, so the fake records no call at all.
func TestInvalidInputs(t *testing.T) {
	checktest.Run(t, invalidCases(), func(r *task.Run) ([]string, error) {
		f := onFake()
		opened := false
		err := run(r, func() (winlogon, error) { opened = true; return f, nil })
		if opened {
			f.calls = append(f.calls, "opened")
		}
		return f.calls, err
	})
}

// TestPasswordNeverInErrors: an invalid password is named, never shown, also in the log.
func TestPasswordNeverInErrors(t *testing.T) {
	for _, p := range []string{"Top\nSecret1", "Top\tSecret1", "TopSecret1" + strings.Repeat("x", 300)} {
		var out bytes.Buffer
		task.Out = &out
		t.Setenv("INPUT_USERNAME", "kiosk")
		t.Setenv("INPUT_PASSWORD", p)
		f := onFake()
		err := run(&task.Run{}, f.open)
		if err == nil || strings.Contains(err.Error(), "TopSecret1") || strings.Contains(err.Error(), "Secret1") {
			t.Errorf("err %v", err)
		}
		if !strings.HasPrefix(out.String(), "##mz[task.setsecret]") || strings.Count(out.String(), "\n") != 1 {
			t.Errorf("log %q", out.String())
		}
	}
}

func FuzzInputs(f *testing.F) {
	for _, c := range invalidCases() {
		f.Add(c.Inputs["state"], c.Inputs["username"], c.Inputs["password"], c.Inputs["logonCount"], false)
	}
	f.Add("present", "kiosk", pw, "3", false)
	f.Add("absent", "", "", "", true)
	f.Add("", `CONTOSO\svc`, "", "0", true)
	task.Out = io.Discard
	f.Fuzz(func(t *testing.T, state, username, password, count string, checkOnly bool) {
		for _, s := range []string{state, username, password, count} {
			if strings.ContainsRune(s, 0) {
				return // an environment variable cannot hold a NUL
			}
		}
		setInputs(t, map[string]string{"state": state, "username": username, "password": password, "logonCount": count})
		fk := onFake()
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fk.open)
		if err != nil && (len(fk.calls) > 0 || r.Changed) {
			t.Fatalf("error %v, yet calls %q", err, fk.calls)
		}
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		if msg, ok := strings.CutPrefix(fmt.Sprint(err), "the input password"); ok && len(password) > 8 && strings.Contains(msg, password) {
			t.Fatalf("the error shows the password: %v", err)
		}
	})
}
