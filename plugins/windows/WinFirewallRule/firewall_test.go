// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

type fake struct {
	rules    []rule
	calls    []string
	readyErr error
}

func (f *fake) Ready() error                { return f.readyErr }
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

// withAddr is r with addresses, a service and a group as the firewall reports them.
func withAddr(r rule) rule {
	r.LocalAddress, r.RemoteAddress = []string{"10.0.0.0/255.0.0.0"}, []string{"LocalSubnet", "192.168.1.5"}
	r.Service, r.Group, r.DisplayGroup = "W3SVC", "Minzo apps", "Minzo apps"
	return r
}

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{"10.0.0.0/8": "10.0.0.0/8", "10.1.2.3/255.0.0.0": "10.0.0.0/8", "10.0.0.1/32": "10.0.0.1",
		"fe80::1/64": "fe80::/64", "::1": "::1", "intranet": "Intranet", " 10.0.0.1 - 10.0.0.9 ": "10.0.0.1-10.0.0.9", "0.0.0.0/0": "0.0.0.0/0"} {
		if got, err := address(in); err != nil || got != want {
			t.Errorf("address(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "10.0.0.256", "10.0.0.0/33", "10.0.0.0/255.0.255.0", "fe80::/129", "10.0.0.1-fe80::1", "host.example.com", "10.0.0.0/x", "-1"} {
		if got, err := address(bad); err == nil {
			t.Errorf("address(%q) = %q, want an error", bad, got)
		}
	}
	for in, want := range map[string]string{"8": "8", "8:*": "8", "3:4": "3:4", "ANY": "Any"} {
		if got, err := icmp(in); err != nil || got != want {
			t.Errorf("icmp(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"256", "-1", "8:256", "8:", "echo", "8:x"} {
		if got, err := icmp(bad); err == nil {
			t.Errorf("icmp(%q) = %q, want an error", bad, got)
		}
	}
}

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
		{"create with addresses, service and group", nil, map[string]string{"LOCALIP": "10.0.0.0/8", "REMOTEIP": "LocalSubnet, 192.168.1.5", "SERVICE": "W3SVC", "GROUP": "Minzo apps"}, false,
			"create Action=Allow Direction=Inbound DisplayName=Web Enabled=True Group=Minzo apps LocalAddress=[10.0.0.0/8] RemoteAddress=[LocalSubnet 192.168.1.5] Service=W3SVC", true},
		{"addresses as Windows shows them are kept", []rule{withAddr(web)}, with(map[string]string{"LOCALIP": "10.1.2.3/8", "REMOTEIP": "192.168.1.5,localsubnet", "SERVICE": "w3svc", "GROUP": "Minzo apps"}), false, "", false},
		{"a group that differs is set", []rule{withAddr(web)}, with(map[string]string{"GROUP": "Remote Desktop"}), false, "update {id-1} Group=Remote Desktop", true},
		{"a group by its display name is kept", []rule{func() rule {
			r := withAddr(web)
			r.Group = "@FirewallAPI.dll,-28752"
			r.DisplayGroup = "Remote Desktop"
			return r
		}()},
			with(map[string]string{"GROUP": "Remote Desktop"}), false, "", false},
		{"addresses that differ are set", []rule{withAddr(web)}, with(map[string]string{"REMOTEIP": "any"}), false, "update {id-1} RemoteAddress=[any]", true},
		{"icmp types", nil, map[string]string{"PROTOCOL": "icmpv4", "ICMPTYPECODE": "8, 3:4"}, false,
			"create Action=Allow Direction=Inbound DisplayName=Web Enabled=True IcmpType=[8 3:4] Protocol=ICMPv4", true},
		{"icmp types as read back are kept", []rule{{ID: "x", Enabled: "True", Direction: "Inbound", Action: "Allow", Protocol: "ICMPv4", IcmpType: []string{"3:4", "8"}}},
			map[string]string{"PROTOCOL": "icmpv4", "ICMPTYPECODE": "8:*,3:4"}, false, "", false},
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

// TestNotReady: an agent that cannot make the change, such as one that is not an administrator, fails before
// it, so the step reports no change; checkOnly still reports it.
func TestNotReady(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "Web")
	notReady := errors.New("this change needs an agent running as administrator")
	f := &fake{}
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
