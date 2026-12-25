// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

// fake answers Find as the script does: the entries whose address or client matches.
type fake struct {
	entries  []entry
	roleErr  error
	readyErr error
	reads    int
	calls    []string
}

func (f *fake) Role() error  { return f.roleErr }
func (f *fake) Ready() error { return f.readyErr }
func (f *fake) Find(ip, mac string) ([]entry, error) {
	f.reads++
	var out []entry
	for _, e := range f.entries {
		if ip != "" && e.IP == ip || mac != "" && strings.EqualFold(e.ClientID, mac) {
			out = append(out, e)
		}
	}
	return out, nil
}
func (f *fake) Apply(cmdlet string, args map[string]any) error {
	f.calls = append(f.calls, cmdlet+" "+show(args))
	return nil
}

func show(p map[string]any) string {
	var s []string
	for k, v := range p {
		s = append(s, fmt.Sprintf("%s=%v", k, v))
	}
	sort.Strings(s)
	return strings.Join(s, " ")
}

var inputNames = []string{"mac", "ip", "scopeId", "type", "state", "reservationName", "description", "duration", "dnsHostname", "dnsRegtype", "computerName"}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, n := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(n), in[n])
	}
	hostname = func() (string, error) { return "DHCP01", nil }
	now = func() time.Time { return time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC) }
}

const pc1 = "00-15-5d-01-02-03"

var (
	lease50  = entry{IP: "192.168.1.50", ScopeID: "192.168.1.0", ClientID: pc1, HostName: "pc1.corp.test", State: "Active"}
	resv50   = entry{IP: "192.168.1.50", ScopeID: "192.168.1.0", ClientID: pc1, Reserved: true, Name: "pc1", Description: "desk", State: "ActiveReservation"}
	idle50   = entry{IP: "192.168.1.50", ScopeID: "192.168.1.0", ClientID: pc1, Reserved: true, Name: "pc1", State: "InactiveReservation"}
	other50  = entry{IP: "192.168.1.50", ScopeID: "192.168.1.0", ClientID: "00-15-5d-09-09-09", State: "Active"}
	resv60   = entry{IP: "192.168.1.60", ScopeID: "192.168.1.0", ClientID: pc1, Reserved: true, Name: "pc1", State: "InactiveReservation"}
	lease70  = entry{IP: "192.168.1.70", ScopeID: "192.168.1.0", ClientID: pc1, State: "Active"}
	scope2ip = entry{IP: "10.0.0.50", ScopeID: "10.0.0.0", ClientID: pc1, State: "Active"}
)

func TestRun(t *testing.T) {
	cases := []struct {
		name    string
		entries []entry
		in      map[string]string
		calls   []string
		err     string
	}{
		{"lease to reservation by mac", []entry{lease50}, map[string]string{"mac": "00:15:5D:01:02:03"},
			[]string{"Add-DhcpServerv4Reservation ClientId=" + pc1 + " IPAddress=192.168.1.50 Name=pc1.corp.test ScopeId=192.168.1.0"}, ""},
		{"lease to reservation by ip with a name", []entry{lease50}, map[string]string{"ip": "192.168.1.50", "reservationName": "Printer", "description": "floor 2"},
			[]string{"Add-DhcpServerv4Reservation ClientId=" + pc1 + " Description=floor 2 IPAddress=192.168.1.50 Name=Printer ScopeId=192.168.1.0"}, ""},
		{"reservation as wanted", []entry{resv50}, map[string]string{"ip": "192.168.1.50", "mac": pc1, "reservationName": "pc1", "description": "desk", "scopeId": "192.168.1.0"}, nil, ""},
		{"reservation, nothing given", []entry{resv50}, map[string]string{"mac": "0015.5d01.0203"}, nil, ""},
		{"reservation name", []entry{resv50}, map[string]string{"ip": "192.168.1.50", "reservationName": "pc1-new"},
			[]string{"Set-DhcpServerv4Reservation IPAddress=192.168.1.50 Name=pc1-new"}, ""},
		{"new reservation", nil, map[string]string{"ip": "192.168.1.80", "mac": pc1, "scopeId": "192.168.1.0", "reservationName": "pc1"},
			[]string{"Add-DhcpServerv4Reservation ClientId=" + pc1 + " IPAddress=192.168.1.80 Name=pc1 ScopeId=192.168.1.0"}, ""},
		{"new reservation while the client has a lease elsewhere", []entry{lease70}, map[string]string{"ip": "192.168.1.80", "mac": pc1, "scopeId": "192.168.1.0"},
			[]string{"Add-DhcpServerv4Reservation ClientId=" + pc1 + " IPAddress=192.168.1.80 ScopeId=192.168.1.0"}, ""},
		{"new reservation without a scope", nil, map[string]string{"ip": "192.168.1.80", "mac": pc1}, nil, "the input scopeId is needed"},
		{"new reservation without an ip", nil, map[string]string{"mac": pc1, "scopeId": "192.168.1.0"}, nil, "the inputs ip and mac are both needed"},
		{"address held by another client", []entry{other50}, map[string]string{"ip": "192.168.1.50", "mac": pc1, "scopeId": "192.168.1.0"}, nil, "belongs to the client 00-15-5d-09-09-09"},
		{"client reserved elsewhere", []entry{resv60}, map[string]string{"ip": "192.168.1.50", "mac": pc1, "scopeId": "192.168.1.0"}, nil, "has the reservation 192.168.1.60"},
		{"client with two addresses", []entry{lease70, resv60}, map[string]string{"mac": pc1}, nil, "holds 2 addresses"},
		{"other scope", []entry{scope2ip}, map[string]string{"mac": pc1, "scopeId": "192.168.1.0"}, nil, "is in the scope 10.0.0.0"},
		{"reservation to lease", []entry{resv50}, map[string]string{"ip": "192.168.1.50", "type": "lease"},
			[]string{"Remove-DhcpServerv4Reservation IPAddress=192.168.1.50",
				"Add-DhcpServerv4Lease ClientId=" + pc1 + " Description=desk IPAddress=192.168.1.50 ScopeId=192.168.1.0"}, ""},
		{"lease as wanted", []entry{lease50}, map[string]string{"mac": pc1, "type": "lease", "duration": "8"}, nil, ""},
		{"new lease", nil, map[string]string{"ip": "192.168.1.90", "mac": pc1, "scopeId": "192.168.1.0", "type": "lease", "duration": "2",
			"dnsHostname": "pc1.corp.test", "dnsRegtype": "aptr", "description": "lab"},
			[]string{"Add-DhcpServerv4Lease ClientId=" + pc1 + " Description=lab DnsRR=AandPTR HostName=pc1.corp.test IPAddress=192.168.1.90 LeaseExpiryTime=2026-12-27T10:00:00 ScopeId=192.168.1.0"}, ""},
		{"new lease, no DNS", nil, map[string]string{"ip": "192.168.1.90", "mac": pc1, "scopeId": "192.168.1.0", "type": "lease", "dnsRegtype": "noreg"},
			[]string{"Add-DhcpServerv4Lease ClientId=" + pc1 + " DnsRR=NoRegistration IPAddress=192.168.1.90 ScopeId=192.168.1.0"}, ""},
		{"remove a reservation in use", []entry{resv50}, map[string]string{"mac": pc1, "state": "absent"},
			[]string{"Remove-DhcpServerv4Reservation IPAddress=192.168.1.50", "Remove-DhcpServerv4Lease IPAddress=192.168.1.50 ScopeId=192.168.1.0"}, ""},
		{"remove an idle reservation", []entry{idle50}, map[string]string{"ip": "192.168.1.50", "state": "absent"},
			[]string{"Remove-DhcpServerv4Reservation IPAddress=192.168.1.50"}, ""},
		{"remove a lease", []entry{lease50}, map[string]string{"ip": "192.168.1.50", "state": "absent", "type": "lease"},
			[]string{"Remove-DhcpServerv4Lease IPAddress=192.168.1.50 ScopeId=192.168.1.0"}, ""},
		{"remove every address of a client", []entry{lease70, resv60}, map[string]string{"mac": pc1, "state": "absent"},
			[]string{"Remove-DhcpServerv4Lease IPAddress=192.168.1.70 ScopeId=192.168.1.0", "Remove-DhcpServerv4Reservation IPAddress=192.168.1.60"}, ""},
		{"remove only what matches both", []entry{other50, lease70}, map[string]string{"ip": "192.168.1.50", "mac": pc1, "state": "absent"}, nil, ""},
		{"local computer name", []entry{resv50}, map[string]string{"mac": pc1, "computerName": "dhcp01.corp.test"}, nil, ""},
		{"remove nothing", nil, map[string]string{"ip": "192.168.1.50", "state": "absent"}, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			task.Out = io.Discard
			setInputs(t, c.in)
			for _, checkOnly := range []bool{false, true} {
				f := &fake{entries: c.entries}
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, f)
				if c.err != "" {
					if err == nil || !strings.Contains(err.Error(), c.err) || len(f.calls) > 0 || r.Changed {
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
				if got := strings.Join(f.calls, "\n"); got != strings.Join(want, "\n") {
					t.Fatalf("checkOnly %v: calls\n%s\nwant\n%s", checkOnly, got, strings.Join(want, "\n"))
				}
				if r.Changed != (len(c.calls) > 0) {
					t.Fatalf("checkOnly %v: changed %v", checkOnly, r.Changed)
				}
			}
		})
	}
}

func TestOutputs(t *testing.T) {
	var b strings.Builder
	task.Out = &b
	setInputs(t, map[string]string{"mac": pc1})
	if err := run(&task.Run{}, &fake{entries: []entry{lease50}}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"variable=ipAddress;isOutput=true]192.168.1.50", "variable=mac;isOutput=true]" + pc1, "variable=scopeId;isOutput=true]192.168.1.0"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, b.String())
		}
	}
}

func TestRoleMissing(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"mac": pc1})
	f := &fake{roleErr: errors.New("this task needs the DHCP Server role")}
	if err := run(&task.Run{CheckOnly: true}, f); err == nil || !strings.Contains(err.Error(), "needs the DHCP Server role") || f.reads > 0 {
		t.Fatalf("err %v, reads %d", err, f.reads)
	}
}

func TestScriptCoversCmdlets(t *testing.T) {
	for _, c := range []string{"Add-DhcpServerv4Reservation", "Set-DhcpServerv4Reservation", "Remove-DhcpServerv4Reservation", "Add-DhcpServerv4Lease", "Remove-DhcpServerv4Lease"} {
		if !strings.Contains(applyScript, "'"+c+"' {") {
			t.Errorf("the apply script has no branch for %s", c)
		}
	}
	for _, s := range []string{findScript, applyScript} {
		if strings.Contains(s, "$env:") || strings.Contains(s, "Invoke-Expression") {
			t.Errorf("a script reads the environment or runs text as code:\n%s", s)
		}
	}
}

func TestMac(t *testing.T) {
	for in, want := range map[string]string{"00-15-5D-01-02-03": pc1, "00:15:5d:01:02:03": pc1, "00155d010203": pc1, "0015.5d01.0203": pc1} {
		if got := mac(in); got != want {
			t.Errorf("mac(%q) = %q, want %q", in, got, want)
		}
	}
	for _, bad := range []string{"", "00-15-5d-01-02", "00-15-5d-01-02-03-04", "zz-15-5d-01-02-03", "0-15-5d-01-02-03", "00 15 5d 01 02 03"} {
		if got := mac(bad); got != "" {
			t.Errorf("mac(%q) = %q, want none", bad, got)
		}
	}
}

// TestNotAdmin: an agent that is not an administrator fails before the change, so the step reports none;
// checkOnly still reports it.
func TestNotAdmin(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"mac": pc1})
	notAdmin := errors.New("changing DHCP leases and reservations needs an agent running as administrator")
	f := &fake{entries: []entry{lease50}, readyErr: notAdmin}
	r := &task.Run{}
	if err := run(r, f); !errors.Is(err, notAdmin) || r.Changed || len(f.calls) > 0 {
		t.Errorf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, f); err != nil || !r.Changed {
		t.Errorf("checkOnly: err %v, changed %v", err, r.Changed)
	}
}
