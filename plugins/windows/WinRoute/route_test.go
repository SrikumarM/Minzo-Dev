// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake keeps the routes kept across restarts in memory. Delete removes every copy with the destination
// and gateway, as route.exe does.
type fake struct {
	kept                    []route
	listErr, addErr, delErr error
	ready                   error
	calls                   []string
}

func (f *fake) List() ([]route, error) { return slices.Clone(f.kept), f.listErr }
func (f *fake) Add(r route) error {
	f.calls = append(f.calls, "add "+r.String())
	if f.addErr != nil {
		return f.addErr
	}
	f.kept = append(f.kept, r)
	return nil
}
func (f *fake) Delete(r route) error {
	f.calls = append(f.calls, "delete "+r.String())
	if f.delErr != nil {
		return f.delErr
	}
	f.kept = slices.DeleteFunc(f.kept, func(x route) bool { return x.dest == r.dest && x.gateway == r.gateway })
	return nil
}
func (f *fake) Ready() error { return f.ready }
func (f *fake) open() routes { return f }

func mk(dest, gw string, metric int) route {
	return route{netip.MustParsePrefix(dest), netip.MustParseAddr(gw), metric}
}

func TestRun(t *testing.T) {
	other := mk("10.9.0.0/16", "192.168.1.1", 1)
	tests := []struct {
		name      string
		inputs    map[string]string
		kept      []route
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"add new", map[string]string{"destination": "10.20.0.0/16", "gateway": "192.168.1.1"}, []route{other}, false,
			"add 10.20.0.0/16 through 192.168.1.1 with metric 1", true},
		{"already kept", map[string]string{"destination": "10.20.0.0/16", "gateway": "192.168.1.1", "metric": "5"},
			[]route{other, mk("10.20.0.0/16", "192.168.1.1", 5)}, false, "", false},
		{"metric differs", map[string]string{"destination": "10.20.0.0/16", "gateway": "192.168.1.1", "metric": "5"},
			[]route{mk("10.20.0.0/16", "192.168.1.1", 1)}, false,
			"delete 10.20.0.0/16 through 192.168.1.1 with metric 1|add 10.20.0.0/16 through 192.168.1.1 with metric 5", true},
		{"wanted plus a stale copy", map[string]string{"destination": "10.20.0.0/16", "gateway": "192.168.1.1"},
			[]route{mk("10.20.0.0/16", "192.168.1.1", 1), mk("10.20.0.0/16", "192.168.1.1", 7)}, false,
			"delete 10.20.0.0/16 through 192.168.1.1 with metric 1|delete 10.20.0.0/16 through 192.168.1.1 with metric 7|add 10.20.0.0/16 through 192.168.1.1 with metric 1", true},
		{"another gateway is left", map[string]string{"destination": "10.20.0.0/16", "gateway": "192.168.1.2"},
			[]route{mk("10.20.0.0/16", "192.168.1.1", 1)}, false, "add 10.20.0.0/16 through 192.168.1.2 with metric 1", true},
		{"host route", map[string]string{"destination": "192.168.5.7/32", "gateway": "192.168.1.1", "state": "Present"}, nil, false,
			"add 192.168.5.7/32 through 192.168.1.1 with metric 1", true},
		{"checkOnly add", map[string]string{"destination": "10.20.0.0/16", "gateway": "192.168.1.1"}, nil, true, "", true},
		{"checkOnly already kept", map[string]string{"destination": "10.20.0.0/16", "gateway": "192.168.1.1"},
			[]route{mk("10.20.0.0/16", "192.168.1.1", 1)}, true, "", false},
		{"absent by gateway", map[string]string{"destination": "10.20.0.0/16", "gateway": "192.168.1.1", "state": "absent"},
			[]route{mk("10.20.0.0/16", "192.168.1.1", 3), mk("10.20.0.0/16", "192.168.1.2", 1), other}, false,
			"delete 10.20.0.0/16 through 192.168.1.1 with metric 3", true},
		{"absent every gateway", map[string]string{"destination": "10.20.0.0/16", "state": "absent", "metric": "40"},
			[]route{mk("10.20.0.0/16", "192.168.1.1", 3), mk("10.20.0.0/16", "192.168.1.2", 1), other}, false,
			"delete 10.20.0.0/16 through 192.168.1.1 with metric 3|delete 10.20.0.0/16 through 192.168.1.2 with metric 1", true},
		{"absent already gone", map[string]string{"destination": "10.20.0.0/16", "state": "absent"}, []route{other}, false, "", false},
		{"checkOnly absent", map[string]string{"destination": "10.20.0.0/16", "state": "absent"},
			[]route{mk("10.20.0.0/16", "192.168.1.1", 3)}, true, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+task.EnvName(k), v)
			}
			f := &fake{kept: slices.Clone(tt.kept)}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.open); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls {
				t.Errorf("calls %q\nwant  %q", got, tt.calls)
			}
			if r.Changed != tt.changed {
				t.Errorf("changed %v, want %v", r.Changed, tt.changed)
			}
			if tt.checkOnly && tt.changed && !strings.Contains(out.String(), "Would ") {
				t.Errorf("checkOnly does not say what it would do:\n%s", out.String())
			}
			if !tt.checkOnly {
				r2, before := &task.Run{}, len(f.calls)
				if err := run(r2, f.open); err != nil || r2.Changed || len(f.calls) != before {
					t.Errorf("second run: err %v, changed %v, calls %q", err, r2.Changed, f.calls)
				}
			}
		})
	}
}

func TestErrors(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_DESTINATION", "10.20.0.0/16")
	t.Setenv("INPUT_GATEWAY", "192.168.1.1")
	boom := errors.New("boom")
	f := &fake{listErr: boom}
	if err := run(&task.Run{}, f.open); !errors.Is(err, boom) || len(f.calls) > 0 {
		t.Errorf("list error: %v, calls %q", err, f.calls)
	}
	f = &fake{addErr: errors.New("this change needs an agent running as administrator")}
	r := &task.Run{}
	if err := run(r, f.open); err == nil || !strings.Contains(err.Error(), "administrator") || !strings.Contains(err.Error(), "10.20.0.0/16") || !r.Changed {
		t.Errorf("add error: %v, changed %v", err, r.Changed)
	}
	// An agent that is not an administrator fails before the first change, a removal here, so the step reports
	// none; checkOnly still does.
	f = &fake{kept: []route{mk("10.20.0.0/16", "192.168.1.1", 4)}, ready: errAdmin}
	r = &task.Run{}
	if err := run(r, f.open); !errors.Is(err, errAdmin) || !strings.Contains(err.Error(), "10.20.0.0/16") || r.Changed || len(f.calls) > 0 {
		t.Errorf("not admin: %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, f.open); err != nil || !r.Changed {
		t.Errorf("not admin, checkOnly: %v, changed %v", err, r.Changed)
	}
	// A failed removal stops the run before the new route is added.
	f = &fake{kept: []route{mk("10.20.0.0/16", "192.168.1.1", 4)}, delErr: boom}
	if err := run(&task.Run{}, f.open); !errors.Is(err, boom) || len(f.calls) != 1 {
		t.Errorf("delete error: %v, calls %q", err, f.calls)
	}
}

func TestParseKept(t *testing.T) {
	good := map[string]route{
		"10.20.0.0,255.255.0.0,192.168.1.1,1":         mk("10.20.0.0/16", "192.168.1.1", 1),
		"192.168.5.7,255.255.255.255,192.168.1.1,250": mk("192.168.5.7/32", "192.168.1.1", 250),
		"0.0.0.0,0.0.0.0,192.168.1.1,1":               mk("0.0.0.0/0", "192.168.1.1", 1),
	}
	for name, want := range good {
		if got, ok := parseKept(name); !ok || got != want {
			t.Errorf("parseKept(%q) = %v, %v; want %v", name, got, ok, want)
		}
	}
	for _, name := range []string{"", "x", "10.0.0.0,255.0.0.0,192.168.1.1", "10.0.0.0,255.0.255.0,192.168.1.1,1",
		"10.0.0.0,255.0.0.0,fe80::1,1", "10.0.0.0,255.0.0.0,192.168.1.1,x", "10.0.0.0,255.0.0.0,192.168.1.1,1,2"} {
		if _, ok := parseKept(name); ok {
			t.Errorf("parseKept(%q) accepted", name)
		}
	}
}

func TestMask(t *testing.T) {
	for dest, want := range map[string]string{"10.0.0.0/8": "255.0.0.0", "10.20.0.0/16": "255.255.0.0", "10.20.30.0/23": "255.255.254.0", "10.1.2.3/32": "255.255.255.255"} {
		if got := mk(dest, "192.168.1.1", 1).mask(); got != want {
			t.Errorf("%s: mask %s, want %s", dest, got, want)
		}
	}
}
