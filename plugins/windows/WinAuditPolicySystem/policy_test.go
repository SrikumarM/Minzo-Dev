// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake keeps the audit bits per subcategory GUID; its categories are the table's.
type fake struct {
	bits   map[string]uint32
	calls  []string
	getErr error
	setErr error
}

func newFake() *fake {
	f := &fake{bits: map[string]uint32{}}
	for _, c := range categories {
		for _, s := range c.subs {
			f.bits[s.guid] = 0
		}
	}
	return f
}

func (f *fake) Subcategories(cat string) ([]string, error) {
	for _, c := range categories {
		if c.guid == cat {
			var out []string
			for _, s := range c.subs {
				out = append(out, s.guid)
			}
			return out, nil
		}
	}
	return nil, errors.New("not a category")
}
func (f *fake) Get(sub string) (uint32, error) { return f.bits[sub], f.getErr }
func (f *fake) Set(sub string, bits uint32) error {
	f.calls = append(f.calls, fmt.Sprintf("%s=%d", sub, bits))
	if f.setErr != nil {
		return f.setErr
	}
	f.bits[sub] = bits
	return nil
}
func (f *fake) Name(sub string) string {
	if sub == "{11111111-2222-3333-4444-555555555555}" {
		return "Neue Unterkategorie"
	}
	return ""
}
func (f *fake) open() (policy, error) { return f, nil }

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, k := range []string{"category", "subcategory", "auditType"} {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
}

var (
	logon      = g("9215")
	logoff     = g("9216")
	credential = g("923F")
)

func TestRun(t *testing.T) {
	tests := []struct {
		name      string
		in        map[string]string
		start     map[string]uint32
		checkOnly bool
		calls     []string
		changed   bool
		output    string
	}{
		{"subcategory already set", map[string]string{"subcategory": "Logon", "auditType": "success,failure"},
			map[string]uint32{logon: 3}, false, nil, false, `{"Logon":"success and failure"}`},
		{"subcategory success only", map[string]string{"subcategory": "logon", "auditType": "success"},
			map[string]uint32{logon: 3}, false, []string{logon + "=1"}, true, `{"Logon":"success"}`},
		{"subcategory none", map[string]string{"subcategory": "Credential Validation", "auditType": "none"},
			map[string]uint32{credential: 2}, false, []string{credential + "=0"}, true, `{"Credential Validation":"no auditing"}`},
		{"none already", map[string]string{"subcategory": "Credential Validation", "auditType": "None"},
			nil, false, nil, false, ""},
		{"the none bit Windows may report counts as no auditing", map[string]string{"subcategory": "Logoff", "auditType": "none"},
			map[string]uint32{logoff: 4}, false, nil, false, ""},
		{"by GUID without braces", map[string]string{"subcategory": "0cce9215-69ae-11d9-bed3-505054503030", "auditType": "failure"},
			nil, false, []string{logon + "=2"}, true, ""},
		{"by GUID with braces", map[string]string{"subcategory": logon, "auditType": "failure\nsuccess"},
			nil, false, []string{logon + "=3"}, true, ""},
		{"a GUID the table lacks uses Windows' name", map[string]string{"subcategory": "{11111111-2222-3333-4444-555555555555}", "auditType": "success"},
			nil, false, []string{"{11111111-2222-3333-4444-555555555555}=1"}, true, `{"Neue Unterkategorie":"success"}`},
		{"spaces and case do not matter", map[string]string{"subcategory": "user/device claims", "auditType": "success"},
			nil, false, []string{g("9247") + "=1"}, true, ""},
		{"second name", map[string]string{"subcategory": "PNP Activity", "auditType": "success"},
			nil, false, []string{g("9248") + "=1"}, true, ""},
		{"category sets only what differs", map[string]string{"category": "Account Logon", "auditType": "success"},
			map[string]uint32{credential: 1, g("9240"): 3}, false, []string{g("9240") + "=1", g("9241") + "=1", g("9242") + "=1"}, true,
			`{"Credential Validation":"success","Kerberos Authentication Service":"success","Kerberos Service Ticket Operations":"success","Other Account Logon Events":"success"}`},
		{"category all set", map[string]string{"category": "privilege use", "auditType": "failure"},
			map[string]uint32{g("9228"): 2, g("9229"): 2, g("922A"): 2}, false, nil, false, ""},
		{"category by GUID", map[string]string{"category": c("B"), "auditType": "none"},
			map[string]uint32{g("9229"): 1}, false, []string{g("9229") + "=0"}, true, ""},
		{"checkOnly changes nothing", map[string]string{"category": "Logon/Logoff", "auditType": "success"},
			nil, true, nil, true, ""},
		{"checkOnly already set", map[string]string{"subcategory": "Logon", "auditType": "success"},
			map[string]uint32{logon: 1}, true, nil, false, `{"Logon":"success"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			setInputs(t, tt.in)
			f := newFake()
			for k, v := range tt.start {
				f.bits[k] = v
			}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.open); err != nil {
				t.Fatal(err)
			}
			if r.Changed != tt.changed || !slices.Equal(f.calls, tt.calls) {
				t.Errorf("changed %v calls %v; want %v %v\n%s", r.Changed, f.calls, tt.changed, tt.calls, out.String())
			}
			if tt.output != "" && !strings.Contains(out.String(), "variable=currentAuditPolicy") {
				t.Errorf("no currentAuditPolicy output:\n%s", out.String())
			}
			if tt.output != "" && !strings.Contains(out.String(), "]"+tt.output) {
				t.Errorf("output %s missing:\n%s", tt.output, out.String())
			}
			if tt.checkOnly && tt.changed && !strings.Contains(out.String(), "Would set the audit policy of") {
				t.Errorf("no Would line:\n%s", out.String())
			}
			// A second run with the same inputs changes nothing.
			if !tt.checkOnly {
				f.calls = nil
				r2 := &task.Run{}
				if err := run(r2, f.open); err != nil || r2.Changed || len(f.calls) > 0 {
					t.Errorf("second run: err %v changed %v calls %v", err, r2.Changed, f.calls)
				}
			}
		})
	}
}

func TestErrors(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"subcategory": "Logon", "auditType": "success"})
	f := newFake()
	f.getErr = errors.New("boom")
	if err := run(&task.Run{}, f.open); err == nil || !strings.Contains(err.Error(), "read the audit policy of Logon: boom") {
		t.Errorf("get error: %v", err)
	}
	f = newFake()
	f.setErr = errors.New("refused")
	r := &task.Run{}
	if err := run(r, f.open); err == nil || !strings.Contains(err.Error(), "refused") || !r.Changed {
		t.Errorf("set error: %v changed %v", err, r.Changed)
	}
	noAdmin := func() (policy, error) { return nil, errors.New("needs an agent running as administrator") }
	if err := run(&task.Run{CheckOnly: true}, noAdmin); err == nil || !strings.Contains(err.Error(), "administrator") {
		t.Errorf("open error: %v", err)
	}
	setInputs(t, map[string]string{"category": "{11111111-2222-3333-4444-555555555555}", "auditType": "success"})
	if err := run(&task.Run{}, newFake().open); err == nil || !strings.Contains(err.Error(), "the input category") {
		t.Errorf("unknown category GUID: %v", err)
	}
}

// TestTable: every GUID is well formed and appears once, and no name is used twice, so a lookup cannot be ambiguous.
func TestTable(t *testing.T) {
	seen := map[string]bool{}
	names := map[string]bool{}
	n := 0
	for _, c := range categories {
		for _, guid := range append([]string{c.guid}, func() []string {
			var s []string
			for _, x := range c.subs {
				s = append(s, x.guid)
			}
			return s
		}()...) {
			if !guidRe.MatchString(guid) || guid != strings.ToUpper(guid) || seen[guid] {
				t.Errorf("GUID %s bad or repeated", guid)
			}
			seen[guid] = true
		}
		for _, s := range c.subs {
			n++
			for _, name := range s.names {
				if names[fold(name)] {
					t.Errorf("subcategory name %s repeated", name)
				}
				names[fold(name)] = true
			}
		}
	}
	if len(categories) != 9 || n != 59 {
		t.Errorf("%d categories, %d subcategories; want 9 and 59", len(categories), n)
	}
}
