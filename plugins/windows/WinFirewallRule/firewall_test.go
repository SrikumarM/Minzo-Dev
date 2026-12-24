// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

type fake struct {
	rules []rule
	calls []string
}

func (f *fake) Find(string) ([]rule, error) { return f.rules, nil }
func (f *fake) Create(p map[string]any) error {
	f.calls = append(f.calls, "create "+show(p))
	return nil
}
func (f *fake) Update(id string, p map[string]any) error {
	f.calls = append(f.calls, "update "+id+" "+show(p))
	return nil
}
func (f *fake) Remove(name string) error { f.calls = append(f.calls, "remove "+name); return nil }

// show writes params in a stable order.
func show(p map[string]any) string {
	var s []string
	for k, v := range p {
		s = append(s, fmt.Sprintf("%s=%v", k, v))
	}
	sort.Strings(s)
	return strings.Join(s, " ")
}

var web = rule{ID: "{id-1}", DisplayName: "Web", Enabled: "True", Direction: "Inbound", Action: "Allow", Protocol: "TCP",
	LocalPort: []string{"443", "80"}, RemotePort: []string{"Any"}, Program: "Any", Profile: "Domain, Private", Description: "site"}

func TestRun(t *testing.T) {
	webInputs := map[string]string{"PROTOCOL": "tcp", "LOCALPORT": "80, 443", "PROFILES": "private,domain"}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range webInputs {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	tests := []struct {
		name      string
		rules     []rule
		inputs    map[string]string
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"create with defaults", nil, map[string]string{}, false,
			"create Action=Allow Direction=Inbound DisplayName=Web Enabled=True", true},
		{"no protocol or profiles keeps a rule with ports", []rule{web}, map[string]string{}, false, "", false},
		{"create with every setting", nil, with(map[string]string{"ENABLED": "false", "DIRECTION": "out", "ACTION": "block", "REMOTEPORT": "53",
			"PROGRAM": `C:\a.exe`, "DESCRIPTION": "d"}), false,
			`create Action=Block Description=d Direction=Outbound DisplayName=Web Enabled=False LocalPort=[80 443] Profile=Domain, Private Program=C:\a.exe Protocol=TCP RemotePort=[53]`, true},
		{"the same rule is kept", []rule{web}, with(map[string]string{"DESCRIPTION": "site", "PROGRAM": "any"}), false, "", false},
		{"empty optional inputs are kept", []rule{web}, with(nil), false, "", false},
		{"only what differs is set", []rule{web}, with(map[string]string{"LOCALPORT": "8080", "ENABLED": "false"}), false,
			"update {id-1} Enabled=False LocalPort=[8080]", true},
		{"profiles differ", []rule{web}, with(map[string]string{"PROFILES": "public"}), false, "update {id-1} Profile=Public", true},
		{"all three profiles are any", []rule{{ID: "x", Enabled: "True", Direction: "Inbound", Action: "Allow", Protocol: "Any", Profile: "Any"}},
			map[string]string{"PROFILES": "domain, private, public"}, false, "", false},
		{"checkOnly changes nothing", nil, map[string]string{}, true, "", true},
		{"remove", []rule{web, web}, map[string]string{"STATE": "absent"}, false, "remove Web", true},
		{"absent is kept", nil, map[string]string{"STATE": "absent"}, false, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			task.Out = &bytes.Buffer{}
			t.Setenv("INPUT_NAME", "Web")
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{rules: tt.rules}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	for want, in := range map[string]map[string]string{
		"name is required":          {},
		"not one of":                {"NAME": "x", "DIRECTION": "both"},
		"needs protocol tcp or udp": {"NAME": "x", "LOCALPORT": "80"},
		"not domain, private":       {"NAME": "x", "PROFILES": "home"},
		"not true or false":         {"NAME": "x", "ENABLED": "yes"},
		"manages one rule per name": {"NAME": "Web"},
	} {
		t.Run(want, func(t *testing.T) {
			task.Out = &bytes.Buffer{}
			for k, v := range in {
				t.Setenv("INPUT_"+k, v)
			}
			err := run(&task.Run{}, &fake{rules: []rule{web, web}})
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err %v, want %q", err, want)
			}
		})
	}
}
