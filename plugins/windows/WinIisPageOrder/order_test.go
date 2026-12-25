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
// in effective too unless stuck says a web.config holds the list.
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

func (f *fake) Apply(q query, files []string) error {
	f.calls = append(f.calls, q.Location+": "+strings.Join(files, ","))
	f.st.Host = &documents{Enabled: f.st.Host.Enabled, Files: files}
	if !f.stuck {
		f.st.Effective = &documents{Enabled: f.st.Effective.Enabled, Files: files}
	}
	return nil
}

var inputNames = []string{"site", "application", "pageOrder"}

// setInputs sets every input, empty when in leaves it out, so no value leaks from the test before.
func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, n := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(n), in[n])
	}
}

// iis returns a state where both views hold files.
func iis(files ...string) *state {
	return &state{Site: true, App: true, Effective: &documents{Enabled: true, Files: files}, Host: &documents{Enabled: true, Files: files}}
}

func TestRun(t *testing.T) {
	std := []string{"Default.htm", "Default.asp", "index.htm", "index.html", "iisstart.htm"}
	webConfig := iis(std...)
	webConfig.Effective = &documents{Enabled: true, Files: []string{"app.html"}}
	cases := []struct {
		name  string
		st    *state
		in    map[string]string
		calls []string
		err   string
	}{
		{"as wanted", iis("index.html", "default.aspx"), map[string]string{"pageOrder": "index.html,default.aspx"}, nil, ""},
		{"as wanted, one per line", iis("index.html", "default.aspx"), map[string]string{"pageOrder": "index.html\r\ndefault.aspx\n"}, nil, ""},
		{"other order", iis("index.html", "default.aspx"), map[string]string{"pageOrder": "default.aspx,index.html"},
			[]string{"Default Web Site: default.aspx,index.html"}, ""},
		{"replace the inherited list", iis(std...), map[string]string{"pageOrder": "index.html"},
			[]string{"Default Web Site: index.html"}, ""},
		{"add one", iis("index.html"), map[string]string{"pageOrder": "index.html, home.html"},
			[]string{"Default Web Site: index.html,home.html"}, ""},
		{"from an empty list", iis(), map[string]string{"pageOrder": "index.html"},
			[]string{"Default Web Site: index.html"}, ""},
		{"case differs", iis("Index.html"), map[string]string{"pageOrder": "index.html"},
			[]string{"Default Web Site: index.html"}, ""},
		{"application", iis(std...), map[string]string{"application": "/shop", "pageOrder": "shop.html"},
			[]string{"Default Web Site/shop: shop.html"}, ""},
		{"site missing", iis(std...), map[string]string{"site": "Other", "pageOrder": "index.html"}, nil, "the website Other does not exist"},
		{"application missing", iis(std...), map[string]string{"application": "blog", "pageOrder": "index.html"}, nil, "has no application blog"},
		{"no answer", nil, map[string]string{"pageOrder": "index.html"}, nil, "does not exist"},
		{"web.config sets it", webConfig, map[string]string{"pageOrder": "index.html"}, nil, "a web.config of Default Web Site sets its own"},
		{"web.config already as wanted", webConfig, map[string]string{"pageOrder": "app.html"}, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			task.Out = io.Discard
			in := map[string]string{"site": "Default Web Site"}
			for k, v := range c.in {
				in[k] = v
			}
			setInputs(t, in)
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
	setInputs(t, map[string]string{"site": "Default Web Site", "application": "shop/", "pageOrder": "index.html"})
	f := &fake{st: iis("index.html")}
	if err := run(&task.Run{CheckOnly: true}, f); err != nil {
		t.Fatal(err)
	}
	want := query{Site: "Default Web Site", Path: "/shop", Location: "Default Web Site/shop"}
	if len(f.queries) != 1 || f.queries[0] != want {
		t.Fatalf("queries %+v, want %+v", f.queries, want)
	}
}

// TestCanonical: a site and application typed in another case are written where IIS has them.
func TestCanonical(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"site": "default web site", "application": "SHOP", "pageOrder": "index.html"})
	st := iis("default.aspx")
	st.SiteName, st.AppPath = "Default Web Site", "/Shop"
	f := &fake{st: st}
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || f.calls[0] != "Default Web Site/Shop: index.html" {
		t.Fatalf("calls %q", f.calls)
	}
}

// TestWebConfigWins: when a web.config keeps its list, the write is reported as a failure, not as done.
func TestWebConfigWins(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"site": "Default Web Site", "pageOrder": "index.html"})
	f := &fake{st: iis("default.aspx"), stuck: true}
	r := &task.Run{}
	err := run(r, f)
	if err == nil || !strings.Contains(err.Error(), "a web.config there sets them") || !r.Changed || len(f.calls) != 1 {
		t.Fatalf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
}

func TestTurnedOff(t *testing.T) {
	var b strings.Builder
	task.Out = &b
	setInputs(t, map[string]string{"site": "Default Web Site", "pageOrder": "index.html"})
	st := iis("index.html")
	st.Effective.Enabled = false
	if err := run(&task.Run{}, &fake{st: st}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "type=warning]Default documents are turned off") {
		t.Errorf("no warning:\n%s", b.String())
	}
}

func TestRoleMissing(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"site": "Default Web Site", "pageOrder": "index.html"})
	f := &fake{st: iis(), roleErr: errors.New("IIS is not installed on this machine")}
	if err := run(&task.Run{CheckOnly: true}, f); err == nil || !strings.Contains(err.Error(), "IIS is not installed") || f.reads > 0 {
		t.Fatalf("err %v, reads %d", err, f.reads)
	}
}

func TestOutputs(t *testing.T) {
	var b strings.Builder
	task.Out = &b
	setInputs(t, map[string]string{"site": "Default Web Site", "pageOrder": "index.html\ndefault.aspx"})
	if err := run(&task.Run{}, &fake{st: iis()}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "variable=pageOrder;isOutput=true]index.html,default.aspx") {
		t.Errorf("log lacks the pageOrder output:\n%s", b.String())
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
		Files []string `json:"files"`
	}{query{}, nil})
	for _, key := range []string{"site", "path", "location", "files"} {
		if !strings.Contains(string(b), `"`+key+`"`) || !strings.Contains(readScript+applyScript, "$params."+key) {
			t.Errorf("the key %s is not both sent and read: %s", key, b)
		}
	}
}

// TestNotReady: an agent that cannot make the change, such as one that is not an administrator, fails before
// it, so the step reports no change; checkOnly still reports it.
func TestNotReady(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"site": "Default Web Site", "pageOrder": "index.html"})
	notReady := errors.New("this change needs an agent running as administrator")
	f := &fake{st: iis("default.aspx")}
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
