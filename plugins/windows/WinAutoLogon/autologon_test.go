// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake keeps the Winlogon values and the LSA secret in memory.
type fake struct {
	vals      map[string]string
	secret    string
	hasSecret bool
	noRights  bool
	readErr   error
	writeErr  error
	readyErr  error
	calls     []string
}

func (f *fake) Values() (map[string]string, error) {
	out := map[string]string{}
	for k, v := range f.vals {
		out[k] = v
	}
	return out, f.readErr
}
func (f *fake) change(c string) error {
	f.calls = append(f.calls, c)
	return f.writeErr
}
func (f *fake) SetString(name, v string) error {
	if err := f.change("set " + name + "=" + v); err != nil {
		return err
	}
	f.vals[name] = v
	return nil
}
func (f *fake) SetCount(n uint32) error {
	if err := f.change("count " + strconv.Itoa(int(n))); err != nil {
		return err
	}
	f.vals[vCount] = strconv.Itoa(int(n))
	return nil
}
func (f *fake) Delete(name string) error {
	if err := f.change("delete " + name); err != nil {
		return err
	}
	delete(f.vals, name)
	return nil
}
func (f *fake) Secret() (string, bool, error) {
	if f.noRights {
		return "", false, errNoRights
	}
	return f.secret, f.hasSecret, nil
}
func (f *fake) SetSecret(p string) error {
	if err := f.change("secret"); err != nil {
		return err
	}
	f.secret, f.hasSecret = p, true
	return nil
}
func (f *fake) DeleteSecret() error {
	if err := f.change("delete secret"); err != nil {
		return err
	}
	f.secret, f.hasSecret = "", false
	return nil
}
func (f *fake) ComputerName() (string, error) { return "MZ-LAPTOP", nil }
func (f *fake) open() (winlogon, error)       { return f, nil }
func (f *fake) Ready() error                  { return f.readyErr }

const pw = "S3cret!pa55"

func onFake() *fake {
	return &fake{vals: map[string]string{vAuto: "1", vUser: "kiosk", vDomain: "MZ-LAPTOP"}, secret: pw, hasSecret: true}
}

func setInputs(t *testing.T, in map[string]string) {
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name      string
		start     func() *fake
		inputs    map[string]string
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"already on", onFake, map[string]string{"username": "kiosk", "password": pw}, false, "", false},
		{"already on, no password given", onFake, map[string]string{"username": "kiosk"}, false, "", false},
		{"turn on from nothing", func() *fake { return &fake{vals: map[string]string{}} }, map[string]string{"username": "kiosk", "password": pw}, false,
			"set DefaultUserName=kiosk|set DefaultDomainName=MZ-LAPTOP|secret|set AutoAdminLogon=1", true},
		{"from AutoAdminLogon 0", func() *fake { f := onFake(); f.vals[vAuto] = "0"; return f }, map[string]string{"username": "kiosk"}, false, "set AutoAdminLogon=1", true},
		{"new password", onFake, map[string]string{"username": "kiosk", "password": "other"}, false, "secret", true},
		{"other user with a domain", onFake, map[string]string{"username": `CONTOSO\svc`}, false, "set DefaultUserName=svc|set DefaultDomainName=CONTOSO", true},
		{"dot domain is this machine", onFake, map[string]string{"username": `.\kiosk`}, false, "", false},
		{"machine name without case", func() *fake { f := onFake(); f.vals[vDomain] = "mz-laptop"; return f }, map[string]string{"username": "kiosk"}, false, "", false},
		{"bare name replaces a stale domain", func() *fake { f := onFake(); f.vals[vDomain] = "OLD"; return f }, map[string]string{"username": "kiosk"}, false, "set DefaultDomainName=MZ-LAPTOP", true},
		{"UPN leaves the domain", func() *fake { f := onFake(); f.vals[vDomain] = "CONTOSO"; return f }, map[string]string{"username": "kiosk@contoso.com"}, false, "set DefaultUserName=kiosk@contoso.com", true},
		{"UPN", onFake, map[string]string{"username": "kiosk@contoso.com"}, false, "set DefaultUserName=kiosk@contoso.com", true},
		{"plain password moves to the secret", func() *fake {
			return &fake{vals: map[string]string{vAuto: "1", vUser: "kiosk", vDomain: "MZ-LAPTOP", vPlainPwd: "plain1"}}
		}, map[string]string{"username": "kiosk"}, false, "secret|delete DefaultPassword", true},
		{"plain password replaced by a given one", func() *fake { f := onFake(); f.vals[vPlainPwd] = "plain1"; return f }, map[string]string{"username": "kiosk", "password": pw}, false, "delete DefaultPassword", true},
		{"set a count", onFake, map[string]string{"username": "kiosk", "logonCount": "3"}, false, "count 3", true},
		{"same count", func() *fake { f := onFake(); f.vals[vCount] = "3"; return f }, map[string]string{"username": "kiosk", "logonCount": "3"}, false, "", false},
		{"count 0 removes the limit", func() *fake { f := onFake(); f.vals[vCount] = "3"; return f }, map[string]string{"username": "kiosk", "logonCount": "0"}, false, "delete AutoLogonCount", true},
		{"count 0 with no limit", onFake, map[string]string{"username": "kiosk", "logonCount": "0"}, false, "", false},
		{"empty count leaves it", func() *fake { f := onFake(); f.vals[vCount] = "3"; return f }, map[string]string{"username": "kiosk"}, false, "", false},
		{"turn off", func() *fake { f := onFake(); f.vals[vCount] = "2"; return f }, map[string]string{"state": "absent"}, false, "delete secret|delete AutoLogonCount|set AutoAdminLogon=0", true},
		{"turn off removes a plain password", func() *fake {
			return &fake{vals: map[string]string{vAuto: "1", vPlainPwd: "x"}}
		}, map[string]string{"state": "absent"}, false, "delete DefaultPassword|set AutoAdminLogon=0", true},
		{"already off", func() *fake { return &fake{vals: map[string]string{vAuto: "0", vUser: "kiosk"}} }, map[string]string{"state": "absent"}, false, "", false},
		{"off with no values", func() *fake { return &fake{vals: map[string]string{}} }, map[string]string{"state": "ABSENT"}, false, "", false},
		{"checkOnly turn on", func() *fake { return &fake{vals: map[string]string{}} }, map[string]string{"username": "kiosk", "password": pw, "logonCount": "2"}, true, "", true},
		{"checkOnly already on", onFake, map[string]string{"username": "kiosk", "password": pw}, true, "", false},
		{"checkOnly turn off", onFake, map[string]string{"state": "absent"}, true, "", true},
		{"checkOnly without rights skips the password", func() *fake { f := onFake(); f.noRights = true; return f }, map[string]string{"username": "kiosk", "password": "other"}, true, "", false},
		{"checkOnly without rights, off", func() *fake { f := onFake(); f.noRights = true; return f }, map[string]string{"state": "absent"}, true, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			setInputs(t, tt.inputs)
			f := tt.start()
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.open); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls {
				t.Errorf("calls %q, want %q", got, tt.calls)
			}
			if r.Changed != tt.changed {
				t.Errorf("changed %v, want %v", r.Changed, tt.changed)
			}
			assertNoSecretInLog(t, out.String(), tt.inputs["password"], f)
			if !tt.checkOnly {
				r2, before := &task.Run{}, len(f.calls)
				if err := run(r2, f.open); err != nil || r2.Changed || len(f.calls) != before {
					t.Errorf("second run: err %v, changed %v, calls %q", err, r2.Changed, f.calls)
				}
			}
		})
	}
}

// assertNoSecretInLog: each password appears only inside the setsecret line that masks it.
func assertNoSecretInLog(t *testing.T, log, given string, f *fake) {
	t.Helper()
	for _, p := range []string{given, f.vals[vPlainPwd], "plain1", pw} {
		if p == "" {
			continue
		}
		for _, line := range strings.Split(log, "\n") {
			if strings.Contains(line, p) && !strings.HasPrefix(line, "##mz[task.setsecret]") {
				t.Errorf("a password reached the log: %q", line)
			}
		}
	}
	if given != "" && !strings.Contains(log, "##mz[task.setsecret]"+task.Escape(given)) {
		t.Errorf("the password was not masked:\n%s", log)
	}
}

// TestNoRightsRealRunStores: a real run that may not read the secret still stores it; without administrator
// rights the store itself fails.
func TestNoRightsRealRunStores(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	setInputs(t, map[string]string{"username": "kiosk", "password": "other"})
	f := onFake()
	f.noRights = true
	r := &task.Run{}
	if err := run(r, f.open); err != nil || strings.Join(f.calls, "|") != "secret" || !r.Changed || !strings.Contains(out.String(), "cannot be read here") {
		t.Errorf("err %v, calls %q, changed %v", err, f.calls, r.Changed)
	}
	f = onFake()
	f.noRights, f.writeErr = true, errors.New("changing the stored auto logon password needs an agent running as administrator")
	if err := run(&task.Run{}, f.open); err == nil || !strings.Contains(err.Error(), "needs an agent running as administrator") {
		t.Errorf("without administrator rights: %v", err)
	}
	setInputs(t, map[string]string{"state": "absent", "username": "", "password": ""})
	f = onFake()
	f.noRights = true
	if err := run(&task.Run{}, f.open); err != nil || !strings.HasPrefix(strings.Join(f.calls, "|"), "delete secret") {
		t.Errorf("absent: err %v, calls %q", err, f.calls)
	}
}

func TestErrors(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"username": "kiosk", "password": "other"})
	boom := errors.New("boom")
	f := onFake()
	f.readErr = boom
	if err := run(&task.Run{}, f.open); !errors.Is(err, boom) || len(f.calls) > 0 {
		t.Errorf("read error: %v, calls %q", err, f.calls)
	}
	f = onFake()
	f.writeErr = errors.New("changing automatic logon needs an agent running as administrator")
	r := &task.Run{}
	if err := run(r, f.open); err == nil || !strings.Contains(err.Error(), "store the auto logon password") || !r.Changed {
		t.Errorf("write error: %v", err)
	}
	if err := run(&task.Run{}, func() (winlogon, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Errorf("open error: %v", err)
	}
	// An agent that is not an administrator fails before the first change, so the step reports none; checkOnly
	// still reports it.
	notAdmin := errors.New("changing automatic logon needs an agent running as administrator")
	f = onFake()
	f.readyErr = notAdmin
	r = &task.Run{}
	if err := run(r, f.open); !errors.Is(err, notAdmin) || r.Changed || len(f.calls) > 0 {
		t.Errorf("not admin: %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, f.open); err != nil || !r.Changed {
		t.Errorf("not admin, checkOnly: %v, changed %v", err, r.Changed)
	}
}
