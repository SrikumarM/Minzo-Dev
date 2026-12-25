// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake is IIS with one site, Default Web Site, holding the application shop. A write lands in host, and
// in effective too unless stuck says a web.config holds the value.
type fake struct {
	st       *state
	roleErr  error
	readyErr error
	stuck    bool
	reads    int
	queries  []query
	calls    []string
}

func (f *fake) Ready() error { return f.readyErr }
func (f *fake) Role() error  { return f.roleErr }

func (f *fake) Read(q query) (*state, error) {
	f.reads++
	f.queries = append(f.queries, q)
	if f.st == nil {
		return nil, nil
	}
	c := *f.st
	if !strings.EqualFold(q.Site, "Default Web Site") {
		c.Site = false
	}
	if q.Path != "/" && !strings.EqualFold(q.Path, "/shop") {
		c.App = false
	}
	return &c, nil
}

func (f *fake) Apply(q query, c change) error {
	b, _ := json.Marshal(c)
	f.calls = append(f.calls, q.Location+" "+q.Section+" "+string(b))
	apply := func(s *settings) {
		if c.Enabled != nil {
			s.Enabled = *c.Enabled
		}
		if c.Providers != nil {
			s.Providers = c.Providers
		}
		if c.TokenChecking != "" {
			s.TokenChecking = c.TokenChecking
		}
		if c.UseKernelMode != nil {
			s.UseKernelMode = *c.UseKernelMode
		}
	}
	h := *f.st.Host
	apply(&h)
	f.st.Host = &h
	if !f.stuck {
		e := *f.st.Effective
		apply(&e)
		f.st.Effective = &e
	}
	return nil
}

var inputNames = []string{"site", "application", "authType", "enabled", "providers", "tokenChecking", "useKernelMode"}

// setInputs sets every input, empty when in leaves it out, so no value leaks from the test before.
func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, n := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(n), in[n])
	}
}

// iis returns a state where both views hold s.
func iis(s settings) *state {
	e, h := s, s
	return &state{Site: true, App: true, Installed: true, Effective: &e, Host: &h}
}

func winAuth() settings {
	return settings{Enabled: false, Providers: []string{"Negotiate", "NTLM"}, TokenChecking: "None", UseKernelMode: true}
}

func TestRun(t *testing.T) {
	const anon = `Default Web Site system.webServer/security/authentication/anonymousAuthentication `
	const win = `Default Web Site system.webServer/security/authentication/windowsAuthentication `
	base := map[string]string{"site": "Default Web Site"}
	with := func(kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	webConfig := func(s settings, host settings) *state {
		st := iis(s)
		st.Host = &host
		return st
	}
	notInstalled := iis(settings{})
	notInstalled.Installed = false
	cases := []struct {
		name  string
		st    *state
		in    map[string]string
		calls []string
		err   string
	}{
		{"anonymous already on", iis(settings{Enabled: true}), with("authType", "AnonymousAuthentication", "enabled", "true"), nil, ""},
		{"anonymous off", iis(settings{Enabled: true}), with("authType", "AnonymousAuthentication", "enabled", "false"),
			[]string{anon + `{"enabled":false}`}, ""},
		{"authType in lower case", iis(settings{Enabled: true}), with("authType", "anonymousauthentication", "enabled", "false"),
			[]string{anon + `{"enabled":false}`}, ""},
		{"nothing asked", iis(settings{Enabled: true}), with("authType", "BasicAuthentication"), nil, ""},
		{"basic on", iis(settings{}), with("authType", "BasicAuthentication", "enabled", "true"),
			[]string{`Default Web Site system.webServer/security/authentication/basicAuthentication {"enabled":true}`}, ""},
		{"digest on in an application", iis(settings{}), with("authType", "DigestAuthentication", "enabled", "true", "application", "/shop/"),
			[]string{`Default Web Site/shop system.webServer/security/authentication/digestAuthentication {"enabled":true}`}, ""},
		{"client certificate mapping on", iis(settings{}), with("authType", "ClientCertificateMappingAuthentication", "enabled", "true"),
			[]string{`Default Web Site system.webServer/security/authentication/clientCertificateMappingAuthentication {"enabled":true}`}, ""},
		{"windows all at once", iis(winAuth()), with("authType", "WindowsAuthentication", "enabled", "true", "providers", "NTLM, Negotiate",
			"tokenChecking", "require", "useKernelMode", "false"),
			[]string{win + `{"enabled":true,"providers":["NTLM","Negotiate"],"tokenChecking":"Require","useKernelMode":false}`}, ""},
		{"windows as wanted", iis(winAuth()), with("authType", "WindowsAuthentication", "enabled", "false", "providers", "Negotiate,NTLM",
			"tokenChecking", "None", "useKernelMode", "true"), nil, ""},
		{"providers order only", iis(winAuth()), with("authType", "WindowsAuthentication", "providers", "NTLM,Negotiate"),
			[]string{win + `{"providers":["NTLM","Negotiate"]}`}, ""},
		{"providers on new lines", iis(winAuth()), with("authType", "WindowsAuthentication", "providers", "Negotiate:Kerberos\nNTLM"),
			[]string{win + `{"providers":["Negotiate:Kerberos","NTLM"]}`}, ""},
		{"token checking in other case", iis(winAuth()), with("authType", "WindowsAuthentication", "tokenChecking", "none"), nil, ""},
		{"site missing", iis(settings{}), map[string]string{"site": "Other", "authType": "BasicAuthentication", "enabled": "true"}, nil,
			"the website Other does not exist"},
		{"application missing", iis(settings{}), with("authType", "BasicAuthentication", "enabled", "true", "application", "blog"), nil,
			"has no application blog"},
		{"no answer", nil, with("authType", "BasicAuthentication", "enabled", "true"), nil, "does not exist"},
		{"module not installed", notInstalled, with("authType", "BasicAuthentication", "enabled", "true"), nil,
			"needs the IIS role service Basic Authentication (Web-Basic-Auth)"},
		{"module not installed, turning off", func() *state { s := iis(settings{Enabled: true}); s.Installed = false; return s }(),
			with("authType", "BasicAuthentication", "enabled", "false"),
			[]string{`Default Web Site system.webServer/security/authentication/basicAuthentication {"enabled":false}`}, ""},
		{"web.config sets it", webConfig(settings{Enabled: true}, settings{Enabled: false}), with("authType", "AnonymousAuthentication", "enabled", "false"),
			nil, "the input enabled: a web.config of Default Web Site sets"},
		{"web.config already as wanted", webConfig(settings{Enabled: true}, settings{Enabled: false}), with("authType", "AnonymousAuthentication", "enabled", "true"),
			nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			task.Out = io.Discard
			setInputs(t, c.in)
			for _, checkOnly := range []bool{false, true} {
				var st *state
				if c.st != nil {
					cp := *c.st
					st = &cp
				}
				f := &fake{st: st}
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, f)
				if c.err != "" {
					if err == nil || !strings.Contains(err.Error(), c.err) {
						t.Fatalf("err %v, want %q", err, c.err)
					}
					if len(f.calls) > 0 || r.Changed {
						t.Fatalf("calls %q after an error", f.calls)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				want := c.calls
				if checkOnly {
					want = nil
				}
				if strings.Join(f.calls, "\n") != strings.Join(want, "\n") {
					t.Fatalf("checkOnly %v: calls\n%s\nwant\n%s", checkOnly, strings.Join(f.calls, "\n"), strings.Join(want, "\n"))
				}
				if r.Changed != (len(c.calls) > 0) {
					t.Fatalf("checkOnly %v: changed %v", checkOnly, r.Changed)
				}
				if !checkOnly && len(c.calls) > 0 {
					// The second run finds nothing to do.
					f.calls = nil
					r2 := &task.Run{}
					if err := run(r2, f); err != nil || r2.Changed || len(f.calls) > 0 {
						t.Fatalf("second run: err %v, changed %v, calls %q", err, r2.Changed, f.calls)
					}
				}
			}
		})
	}
}

func TestQuery(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"site": "Default Web Site", "application": "shop", "authType": "WindowsAuthentication", "enabled": "true"})
	f := &fake{st: iis(winAuth())}
	if err := run(&task.Run{CheckOnly: true}, f); err != nil {
		t.Fatal(err)
	}
	want := query{Site: "Default Web Site", Path: "/shop", Location: "Default Web Site/shop",
		Section: "system.webServer/security/authentication/windowsAuthentication", Module: "WindowsAuthenticationModule", Windows: true}
	if len(f.queries) != 1 || f.queries[0] != want {
		t.Fatalf("queries %+v, want %+v", f.queries, want)
	}
}

// TestCanonical: a site and application typed in another case are written where IIS has them.
func TestCanonical(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"site": "default web site", "application": "SHOP", "authType": "BasicAuthentication", "enabled": "true"})
	st := iis(settings{})
	st.SiteName, st.AppPath = "Default Web Site", "/Shop"
	f := &fake{st: st}
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || !strings.HasPrefix(f.calls[0], "Default Web Site/Shop system.webServer") {
		t.Fatalf("calls %q", f.calls)
	}
}

// TestWebConfigWins: when a web.config keeps the old value, the write is reported as a failure, not as done.
func TestWebConfigWins(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"site": "Default Web Site", "authType": "AnonymousAuthentication", "enabled": "false"})
	f := &fake{st: iis(settings{Enabled: true}), stuck: true}
	r := &task.Run{}
	err := run(r, f)
	if err == nil || !strings.Contains(err.Error(), "a web.config of Default Web Site sets them") || !r.Changed || len(f.calls) != 1 {
		t.Fatalf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
}

func TestRoleMissing(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"site": "Default Web Site", "authType": "BasicAuthentication", "enabled": "true"})
	f := &fake{st: iis(settings{}), roleErr: errors.New("IIS is not installed on this machine")}
	if err := run(&task.Run{CheckOnly: true}, f); err == nil || !strings.Contains(err.Error(), "IIS is not installed") || f.reads > 0 {
		t.Fatalf("err %v, reads %d", err, f.reads)
	}
}

func TestOutputs(t *testing.T) {
	var b strings.Builder
	task.Out = &b
	setInputs(t, map[string]string{"site": "Default Web Site", "authType": "BasicAuthentication", "enabled": "true"})
	if err := run(&task.Run{}, &fake{st: iis(settings{})}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "variable=enabled;isOutput=true]true") {
		t.Errorf("log lacks the enabled output:\n%s", b.String())
	}
}

// TestScripts: the scripts read no environment, run no text as code, and use the names the Go side sends.
func TestScripts(t *testing.T) {
	for _, s := range []string{readScript, applyScript} {
		if strings.Contains(s, "$env:") || strings.Contains(s, "Invoke-Expression") {
			t.Errorf("a script reads the environment or runs text as code:\n%s", s)
		}
	}
	b, _ := json.Marshal(struct {
		query
		Set change `json:"set"`
	}{query{}, change{}})
	for _, key := range []string{"site", "path", "location", "section", "module", "windows", "set"} {
		if !strings.Contains(string(b), `"`+key+`"`) || !strings.Contains(readScript+applyScript, "$params."+key) {
			t.Errorf("the key %s is not both sent and read: %s", key, b)
		}
	}
	for _, m := range methods {
		if !strings.HasSuffix(m.section, "Authentication") {
			t.Errorf("section %s", m.section)
		}
	}
}

// TestNotReady: an agent that cannot make the change, such as one that is not an administrator, fails before
// it, so the step reports no change; checkOnly still reports it.
func TestNotReady(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"site": "Default Web Site", "authType": "AnonymousAuthentication", "enabled": "false"})
	notReady := errors.New("this change needs an agent running as administrator")
	f := &fake{st: iis(settings{Enabled: true})}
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
