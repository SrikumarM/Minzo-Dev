// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

type fake struct {
	recs     []record
	roleErr  error
	readyErr error
	sets     []rrset // the record sets read
	calls    []string
}

func (f *fake) Role() error  { return f.roleErr }
func (f *fake) Ready() error { return f.readyErr }
func (f *fake) Records(s rrset) ([]record, error) {
	f.sets = append(f.sets, s)
	return f.recs, nil
}
func (f *fake) Add(s rrset, recs []spec, o addOptions) error {
	tag := ""
	if o.AnyCanUpdate {
		tag = " any"
	}
	f.calls = append(f.calls, fmt.Sprintf("add %s %v ttl=%d aging=%v%s", s.Name, recs, o.TTL, o.Aging, tag))
	return nil
}
func (f *fake) Remove(s rrset, keys []string) error {
	f.calls = append(f.calls, fmt.Sprintf("remove %s %q", s.Name, keys))
	return nil
}
func (f *fake) SetTTL(s rrset, keys []string, ttl int) error {
	f.calls = append(f.calls, fmt.Sprintf("ttl %s %q %d", s.Name, keys, ttl))
	return nil
}

// rec is a record as the read script writes it.
func rec(v string, prio, weight, port, ttl int, aged bool) record {
	return record{fmt.Sprintf("%s|%d|%d|%d", v, prio, weight, port), v, prio, weight, port, ttl, aged}
}

var inputNames = []string{"zone", "name", "type", "value", "state", "ttl", "priority", "weight", "port", "aging", "allowUpdateAny", "zoneScope", "computerName"}

// setInputs sets every input, empty when in leaves it out, so no value leaks from the test before.
func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, n := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(n), in[n])
	}
	hostname = func() (string, error) { return "DNS01", nil }
}

func TestRun(t *testing.T) {
	a5, a6 := rec("10.0.0.5", 0, 0, 0, 600, false), rec("10.0.0.6", 0, 0, 0, 600, false)
	cases := []struct {
		name  string
		recs  []record
		in    map[string]string
		calls []string
		err   string
	}{
		{"add A records", nil, map[string]string{"value": "10.0.0.5\n10.0.0.6"},
			[]string{"add www [{10.0.0.5 0 0 0} {10.0.0.6 0 0 0}] ttl=3600 aging=false"}, ""},
		{"A records as wanted, other order", []record{a5, a6}, map[string]string{"value": "10.0.0.6\r\n10.0.0.5\n"}, nil, ""},
		{"A records with the ttl wanted", []record{a5, a6}, map[string]string{"value": "10.0.0.5\n10.0.0.6", "ttl": "600"}, nil, ""},
		{"same value twice", []record{a5}, map[string]string{"value": "10.0.0.5\n10.0.0.5"}, nil, ""},
		{"replace a value, keeping the set's ttl", []record{a5, a6}, map[string]string{"value": "10.0.0.6\n10.0.0.7"},
			[]string{"add www [{10.0.0.7 0 0 0}] ttl=600 aging=false", `remove www ["10.0.0.5|0|0|0"]`}, ""},
		{"ttl", []record{a5, a6}, map[string]string{"value": "10.0.0.5\n10.0.0.6", "ttl": "300"},
			[]string{`ttl www ["10.0.0.5|0|0|0" "10.0.0.6|0|0|0"] 300`}, ""},
		{"aging on", []record{a5}, map[string]string{"value": "10.0.0.5", "aging": "true"},
			[]string{`remove www ["10.0.0.5|0|0|0"]`, "add www [{10.0.0.5 0 0 0}] ttl=600 aging=true"}, ""},
		{"aging as wanted", []record{rec("10.0.0.5", 0, 0, 0, 600, true)}, map[string]string{"value": "10.0.0.5", "aging": "true"}, nil, ""},
		{"aging left empty", []record{rec("10.0.0.5", 0, 0, 0, 600, true)}, map[string]string{"value": "10.0.0.5"}, nil, ""},
		{"AAAA written two ways", []record{rec("fd00::1", 0, 0, 0, 3600, false)}, map[string]string{"type": "AAAA", "value": "FD00:0:0:0::1"}, nil, ""},
		{"CNAME case and dot", []record{rec("Web.Corp.Test.", 0, 0, 0, 3600, false)}, map[string]string{"type": "CNAME", "value": "web.corp.test"}, nil, ""},
		{"CNAME change removes first", []record{rec("old.corp.test.", 0, 0, 0, 3600, false)}, map[string]string{"type": "CNAME", "value": "new.corp.test"},
			[]string{`remove www ["old.corp.test.|0|0|0"]`, "add www [{new.corp.test 0 0 0}] ttl=3600 aging=false"}, ""},
		{"MX preference", []record{rec("mail.corp.test.", 10, 0, 0, 3600, false)}, map[string]string{"name": "@", "type": "MX", "value": "mail.corp.test", "priority": "20"},
			[]string{"add @ [{mail.corp.test 20 0 0}] ttl=3600 aging=false", `remove @ ["mail.corp.test.|10|0|0"]`}, ""},
		{"MX as wanted", []record{rec("mail.corp.test.", 10, 0, 0, 3600, false)}, map[string]string{"name": "corp.test", "type": "MX", "value": "mail.corp.test.", "priority": "10"}, nil, ""},
		{"SRV as wanted", []record{rec("dc1.corp.test.", 0, 100, 389, 600, false)},
			map[string]string{"name": "_ldap._tcp", "type": "SRV", "value": "dc1.corp.test", "priority": "0", "weight": "100", "port": "389"}, nil, ""},
		{"SRV port", []record{rec("dc1.corp.test.", 0, 100, 389, 600, false)},
			map[string]string{"name": "_ldap._tcp", "type": "SRV", "value": "dc1.corp.test", "priority": "0", "weight": "100", "port": "636"},
			[]string{"add _ldap._tcp [{dc1.corp.test 0 100 636}] ttl=600 aging=false", `remove _ldap._tcp ["dc1.corp.test.|0|100|389"]`}, ""},
		{"TXT keeps commas", nil, map[string]string{"type": "TXT", "value": "v=spf1 a,b -all\nx';Write-Output INJECTED;'"},
			[]string{"add www [{v=spf1 a,b -all 0 0 0} {x';Write-Output INJECTED;' 0 0 0}] ttl=3600 aging=false"}, ""},
		{"TXT is exact", []record{rec("Hello", 0, 0, 0, 3600, false)}, map[string]string{"type": "TXT", "value": "hello"},
			[]string{"add www [{hello 0 0 0}] ttl=3600 aging=false", `remove www ["Hello|0|0|0"]`}, ""},
		{"wildcard name", nil, map[string]string{"name": "*", "value": "10.0.0.5"}, []string{"add * [{10.0.0.5 0 0 0}] ttl=3600 aging=false"}, ""},
		{"full name", nil, map[string]string{"name": "WWW.corp.test.", "value": "10.0.0.5"}, []string{"add WWW [{10.0.0.5 0 0 0}] ttl=3600 aging=false"}, ""},
		{"absent removes all", []record{a5, a6}, map[string]string{"state": "absent"}, []string{`remove www ["10.0.0.5|0|0|0" "10.0.0.6|0|0|0"]`}, ""},
		{"absent removes the values given", []record{a5, a6}, map[string]string{"state": "absent", "value": "10.0.0.6\n10.0.0.9"},
			[]string{`remove www ["10.0.0.6|0|0|0"]`}, ""},
		{"aging again and a new value", []record{a5, a6}, map[string]string{"value": "10.0.0.5\n10.0.0.7", "aging": "false", "ttl": "600"},
			[]string{"add www [{10.0.0.7 0 0 0}] ttl=600 aging=false", `remove www ["10.0.0.6|0|0|0"]`}, ""},
		{"aging changes with a stale value", []record{rec("10.0.0.5", 0, 0, 0, 600, true), a6}, map[string]string{"value": "10.0.0.5", "aging": "false"},
			[]string{`remove www ["10.0.0.5|0|0|0"]`, "add www [{10.0.0.5 0 0 0}] ttl=600 aging=false", `remove www ["10.0.0.6|0|0|0"]`}, ""},
		{"allow any update on new records", []record{a5}, map[string]string{"value": "10.0.0.5\n10.0.0.6", "allowUpdateAny": "true"},
			[]string{"add www [{10.0.0.6 0 0 0}] ttl=600 aging=false any"}, ""},
		{"absent and none there", nil, map[string]string{"state": "absent"}, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			task.Out = io.Discard
			in := map[string]string{"zone": "corp.test", "name": "www", "type": "A"}
			for k, v := range c.in {
				in[k] = v
			}
			setInputs(t, in)
			for _, checkOnly := range []bool{false, true} {
				f := &fake{recs: c.recs}
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, f)
				if c.err != "" {
					if err == nil || !strings.Contains(err.Error(), c.err) || len(f.calls) > 0 {
						t.Fatalf("err %v calls %q, want %q and no call", err, f.calls, c.err)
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
				got := strings.Join(f.calls, "\n")
				if got != strings.Join(want, "\n") {
					t.Fatalf("checkOnly %v: calls\n%s\nwant\n%s", checkOnly, got, strings.Join(want, "\n"))
				}
				if r.Changed != (len(c.calls) > 0) {
					t.Fatalf("checkOnly %v: changed %v", checkOnly, r.Changed)
				}
			}
		})
	}
}

func TestReadsTheRightSet(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"zone": "Corp.Test.", "name": "corp.test", "type": "ns", "value": "dns1.corp.test", "zoneScope": "inside"})
	f := &fake{}
	if err := run(&task.Run{CheckOnly: true}, f); err != nil {
		t.Fatal(err)
	}
	if want := (rrset{"Corp.Test", "inside", "@", "NS"}); len(f.sets) != 1 || f.sets[0] != want {
		t.Fatalf("read %+v, want %+v", f.sets, want)
	}
}

func TestRoleMissing(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"zone": "corp.test", "name": "www", "type": "A", "value": "10.0.0.5"})
	f := &fake{roleErr: errors.New("this task needs the DNS Server role")}
	if err := run(&task.Run{CheckOnly: true}, f); err == nil || !strings.Contains(err.Error(), "needs the DNS Server role") || len(f.sets) > 0 {
		t.Fatalf("err %v, reads %d", err, len(f.sets))
	}
}

// TestScripts: each type has its branch in the read and add scripts, and no script reads the environment.
func TestScripts(t *testing.T) {
	for _, typ := range []string{"A", "AAAA", "CNAME", "DHCID", "MX", "NS", "PTR", "SRV", "TXT"} {
		if !strings.Contains(prelude, "'"+typ+"' { $d.") || !strings.Contains(addScript, "'"+typ+"' { $a[") {
			t.Errorf("type %s lacks a branch", typ)
		}
	}
	for _, s := range []string{readScript, addScript, removeScript, ttlScript} {
		if strings.Contains(s, "$env:") || strings.Contains(s, "Invoke-Expression") {
			t.Errorf("a script reads the environment or runs text as code:\n%s", s)
		}
	}
}

// TestNotAdmin: an agent that is not an administrator fails before the change, so the step reports none;
// checkOnly still reports it.
func TestNotAdmin(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"zone": "corp.test", "name": "www", "type": "A", "value": "10.0.0.5"})
	notAdmin := errors.New("changing DNS records needs an agent running as administrator")
	f := &fake{readyErr: notAdmin}
	r := &task.Run{}
	if err := run(r, f); !errors.Is(err, notAdmin) || r.Changed || len(f.calls) > 0 {
		t.Errorf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, f); err != nil || !r.Changed {
		t.Errorf("checkOnly: err %v, changed %v", err, r.Changed)
	}
}
