// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake keeps the three profiles and records each Set.
type fake struct {
	profiles []profile
	calls    []string
	readErr  error
	setErr   error
}

func newFake() *fake {
	return &fake{profiles: []profile{
		{"Domain", "True", "Block", "Allow"},
		{"Private", "True", "NotConfigured", "NotConfigured"},
		{"Public", "False", "Allow", "Allow"},
	}}
}

func (f *fake) Profiles() ([]profile, error) { return slices.Clone(f.profiles), f.readErr }
func (f *fake) Set(name string, set map[string]string) error {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(set)) {
		parts = append(parts, k+"="+set[k])
	}
	f.calls = append(f.calls, name+":"+strings.Join(parts, ","))
	if f.setErr != nil {
		return f.setErr
	}
	for i := range f.profiles {
		if f.profiles[i].Name != name {
			continue
		}
		for k, v := range set {
			switch k {
			case paramEnabled:
				f.profiles[i].Enabled = v
			case paramInbound:
				f.profiles[i].Inbound = v
			case paramOutbound:
				f.profiles[i].Outbound = v
			default:
				return fmt.Errorf("unknown parameter %s", k)
			}
		}
	}
	return nil
}
func (f *fake) open() (firewall, error) { return f, nil }

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, k := range []string{"profiles", "state", "inboundAction", "outboundAction"} {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name      string
		in        map[string]string
		checkOnly bool
		calls     []string
		changed   bool
	}{
		{"domain already on", map[string]string{"profiles": "Domain", "state": "enabled"}, false, nil, false},
		{"public on", map[string]string{"profiles": "public", "state": "enabled"}, false, []string{"Public:Enabled=True"}, true},
		{"all three on by default", map[string]string{"state": "enabled"}, false, []string{"Public:Enabled=True"}, true},
		{"turn one off", map[string]string{"profiles": "Private", "state": "disabled"}, false, []string{"Private:Enabled=False"}, true},
		{"block inbound everywhere", map[string]string{"inboundAction": "block"}, false,
			[]string{"Private:DefaultInboundAction=Block", "Public:DefaultInboundAction=Block"}, true},
		{"not configured already", map[string]string{"profiles": "Private", "inboundAction": "notConfigured", "outboundAction": "notconfigured"}, false, nil, false},
		{"not configured set", map[string]string{"profiles": "Domain", "outboundAction": "notConfigured"}, false,
			[]string{"Domain:DefaultOutboundAction=NotConfigured"}, true},
		{"several values in one call", map[string]string{"profiles": "Public\nDomain", "state": "enabled", "inboundAction": "block", "outboundAction": "allow"}, false,
			[]string{"Public:DefaultInboundAction=Block,Enabled=True"}, true},
		{"duplicates collapse", map[string]string{"profiles": "Public,public,PUBLIC", "outboundAction": "block"}, false,
			[]string{"Public:DefaultOutboundAction=Block"}, true},
		{"checkOnly changes nothing", map[string]string{"state": "disabled"}, true, nil, true},
		{"checkOnly already set", map[string]string{"profiles": "Domain", "inboundAction": "block"}, true, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			setInputs(t, tt.in)
			f := newFake()
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.open); err != nil {
				t.Fatal(err)
			}
			if r.Changed != tt.changed || !slices.Equal(f.calls, tt.calls) {
				t.Errorf("changed %v calls %v; want %v %v\n%s", r.Changed, f.calls, tt.changed, tt.calls, out.String())
			}
			if tt.checkOnly && tt.changed && !strings.Contains(out.String(), "Would set the") {
				t.Errorf("no Would line:\n%s", out.String())
			}
			if strings.Contains(fmt.Sprint(tt.calls), "Enabled=False") && !strings.Contains(out.String(), "type=warning") {
				t.Errorf("turning a profile off gave no warning:\n%s", out.String())
			}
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
	setInputs(t, map[string]string{"state": "enabled"})
	f := newFake()
	f.readErr = errors.New("the PowerShell module NetSecurity is not installed on this agent")
	if err := run(&task.Run{}, f.open); err == nil || !strings.Contains(err.Error(), "NetSecurity") {
		t.Errorf("read error: %v", err)
	}
	f = newFake()
	f.setErr = errors.New("Access is denied")
	r := &task.Run{}
	if err := run(r, f.open); err == nil || !strings.Contains(err.Error(), "denied") || !r.Changed {
		t.Errorf("set error: %v changed %v", err, r.Changed)
	}
	f = newFake()
	f.profiles = f.profiles[:2]
	if err := run(&task.Run{}, f.open); err == nil || !strings.Contains(err.Error(), "Public is not on this machine") {
		t.Errorf("missing profile: %v", err)
	}
}
