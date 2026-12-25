// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake holds adapters; Set records the call and, unless ignore is set, applies it, so the read-back
// after a real run sees it. both makes Set also reset the other family, as a provider quirk would.
type fake struct {
	adapters []adapter
	calls    []string
	ignore   bool
	both     bool
	setErr   error
	readErr  error
	readyErr error
}

func (f *fake) Adapters() ([]adapter, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	out := make([]adapter, len(f.adapters))
	for i, a := range f.adapters {
		a.Static = [2][]string{slices.Clone(a.Static[0]), slices.Clone(a.Static[1])}
		out[i] = a
	}
	return out, nil
}

func (f *fake) Ready() error { return f.readyErr }
func (f *fake) Set(a adapter, fam family, servers []string) error {
	f.calls = append(f.calls, fmt.Sprintf("%s %s [%s]", a.Alias, fam, strings.Join(servers, ",")))
	if f.setErr != nil {
		return f.setErr
	}
	if f.ignore {
		return nil
	}
	for i := range f.adapters {
		if f.adapters[i].Index == a.Index {
			f.adapters[i].Static[fam] = slices.Clone(servers)
			if f.both {
				f.adapters[i].Static[1-fam] = nil
			}
		}
	}
	return nil
}

func machine() []adapter {
	return []adapter{
		{Alias: "Ethernet", Index: 5, Up: true, Enabled: [2]bool{true, true}, Static: [2][]string{{"10.0.0.53", "10.0.0.54"}, {"2001:db8::53"}}, Active: []string{"10.0.0.53"}},
		{Alias: "Wi-Fi", Index: 23, Up: true, Enabled: [2]bool{true, true}, Active: []string{"192.168.100.1"}},
		{Alias: "Local Area Connection* 3", Index: 3, Up: false, Enabled: [2]bool{true, true}},
		{Alias: "OnlyV4", Index: 7, Up: true, Enabled: [2]bool{true, false}},
		{Alias: "Down", Index: 9, Up: false, Enabled: [2]bool{true, true}, Static: [2][]string{{"10.9.9.9"}, nil}},
		{Alias: "Loopback Pseudo-Interface 1", Index: 1, Up: true, Loopback: true, Enabled: [2]bool{true, true}},
	}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name      string
		inputs    map[string]string
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"already set", map[string]string{"adapter": "Ethernet", "servers": "10.0.0.53\n10.0.0.54"}, false, "", false},
		{"written another way is the same", map[string]string{"adapter": "ethernet", "servers": " 10.0.0.53 , 10.0.0.54 "}, false, "", false},
		{"order differs", map[string]string{"adapter": "Ethernet", "servers": "10.0.0.54\n10.0.0.53"}, false, "Ethernet IPv4 [10.0.0.54,10.0.0.53]", true},
		{"one more server", map[string]string{"adapter": "Ethernet", "servers": "10.0.0.53,10.0.0.54,10.0.0.55"}, false, "Ethernet IPv4 [10.0.0.53,10.0.0.54,10.0.0.55]", true},
		{"DHCP gives the same server but none is set", map[string]string{"adapter": "Wi-Fi", "servers": "192.168.100.1"}, false, "Wi-Fi IPv4 [192.168.100.1]", true},
		{"reset to DHCP", map[string]string{"adapter": "Ethernet"}, false, "Ethernet IPv4 []", true},
		{"reset when already DHCP", map[string]string{"adapter": "Wi-Fi", "servers": "  "}, false, "", false},
		{"ipv6 only touches ipv6", map[string]string{"adapter": "Ethernet", "addressFamily": "ipv6", "servers": "2001:DB8:0::53"}, false, "", false},
		{"ipv6 change", map[string]string{"adapter": "Ethernet", "addressFamily": "IPv6", "servers": "2001:db8::1"}, false, "Ethernet IPv6 [2001:db8::1]", true},
		{"ipv6 reset", map[string]string{"adapter": "Ethernet", "addressFamily": "ipv6"}, false, "Ethernet IPv6 []", true},
		{"both split by family", map[string]string{"adapter": "Wi-Fi", "addressFamily": "both", "servers": "1.1.1.1\n2606:4700:4700::1111\n1.0.0.1"}, false,
			"Wi-Fi IPv4 [1.1.1.1,1.0.0.1]|Wi-Fi IPv6 [2606:4700:4700::1111]", true},
		{"both reset", map[string]string{"adapter": "Ethernet", "addressFamily": "both"}, false, "Ethernet IPv4 []|Ethernet IPv6 []", true},
		{"both only one family differs", map[string]string{"adapter": "Ethernet", "addressFamily": "both", "servers": "10.0.0.53,10.0.0.54,2001:db8::54"}, false,
			"Ethernet IPv6 [2001:db8::54]", true},
		{"star sets connected adapters only", map[string]string{"adapter": "*", "servers": "10.0.0.53\n10.0.0.54"}, false,
			"Wi-Fi IPv4 [10.0.0.53,10.0.0.54]|OnlyV4 IPv4 [10.0.0.53,10.0.0.54]", true},
		{"star with ipv6 skips adapters without it", map[string]string{"adapter": "*", "addressFamily": "ipv6", "servers": "2001:db8::53"}, false,
			"Wi-Fi IPv6 [2001:db8::53]", true},
		{"star reset", map[string]string{"adapter": "*"}, false, "Ethernet IPv4 []", true},
		{"name with a star matches as written", map[string]string{"adapter": "Local Area Connection* 3", "servers": "10.1.1.1"}, false,
			"Local Area Connection* 3 IPv4 [10.1.1.1]", true},
		{"a disconnected adapter can be named", map[string]string{"adapter": "Down", "servers": "10.9.9.9"}, false, "", false},
		{"checkOnly changes nothing", map[string]string{"adapter": "Ethernet", "servers": "8.8.8.8"}, true, "", true},
		{"checkOnly star", map[string]string{"adapter": "*", "addressFamily": "both", "servers": "8.8.8.8,2001:4860:4860::8888"}, true, "", true},
		{"checkOnly in state", map[string]string{"adapter": "Ethernet", "servers": "10.0.0.53,10.0.0.54", "checkOnly": "true"}, true, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := &bytes.Buffer{}
			task.Out = out
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+task.EnvName(k), v)
			}
			f := &fake{adapters: machine()}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
			if tt.checkOnly && tt.changed && !strings.Contains(out.String(), "Would ") {
				t.Errorf("checkOnly logged no Would line:\n%s", out)
			}
			if tt.checkOnly {
				return
			}
			// A second identical run changes nothing.
			f.calls = nil
			r = &task.Run{}
			if err := run(r, f); err != nil || r.Changed || len(f.calls) > 0 {
				t.Errorf("second run: err %v changed %v calls %q", err, r.Changed, f.calls)
			}
		})
	}
}

func TestRunFailures(t *testing.T) {
	missing := errors.New("powershell.exe is not on this machine")
	tests := []struct {
		name   string
		inputs map[string]string
		f      *fake
		want   string
		calls  int
	}{
		{"unknown adapter lists the names", map[string]string{"adapter": "Ethernet 9"}, &fake{adapters: machine()}, "Ethernet, Local Area Connection* 3", 0},
		{"unknown adapter leaves out loopback", map[string]string{"adapter": "x"}, &fake{adapters: machine()}, "Down, Ethernet,", 0},
		{"pattern is not supported", map[string]string{"adapter": "Eth*"}, &fake{adapters: machine()}, "Patterns are not supported", 0},
		{"family turned off", map[string]string{"adapter": "OnlyV4", "addressFamily": "ipv6", "servers": "2001:db8::1"}, &fake{adapters: machine()}, "has IPv6 turned off", 0},
		{"both on a v4-only adapter", map[string]string{"adapter": "OnlyV4", "addressFamily": "both"}, &fake{adapters: machine()}, "has IPv6 turned off", 0},
		{"star matches nothing", map[string]string{"adapter": "*"}, &fake{adapters: machine()[2:3]}, "no connected adapter has IPv4", 0},
		{"two adapters differ only in case", map[string]string{"adapter": "LAN"},
			&fake{adapters: []adapter{{Alias: "lan", Index: 1, Enabled: [2]bool{true, true}}, {Alias: "Lan", Index: 2, Enabled: [2]bool{true, true}}}}, "in different case", 0},
		{"read fails", map[string]string{"adapter": "Ethernet"}, &fake{readErr: errors.New("list the network adapters: denied")}, "denied", 0},
		{"missing tool", map[string]string{"adapter": "Ethernet"}, &fake{adapters: machine(), readyErr: missing}, "powershell.exe is not on this machine", 0},
		{"not administrator", map[string]string{"adapter": "Ethernet"}, &fake{adapters: machine(), readyErr: errors.New("changing DNS servers needs an agent running as administrator")},
			"needs an agent running as administrator", 0},
		{"set fails", map[string]string{"adapter": "Ethernet"}, &fake{adapters: machine(), setErr: errors.New("boom")}, "boom", 1},
		{"Windows did not keep the servers", map[string]string{"adapter": "Ethernet", "servers": "8.8.8.8"}, &fake{adapters: machine(), ignore: true}, "read 10.0.0.53, 10.0.0.54, not 8.8.8.8", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			task.Out = &bytes.Buffer{}
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+task.EnvName(k), v)
			}
			r := &task.Run{}
			err := run(r, tt.f)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err %v, want %q", err, tt.want)
			}
			if len(tt.f.calls) != tt.calls {
				t.Errorf("calls %q, want %d", tt.f.calls, tt.calls)
			}
			// A failure before the first call, such as a missing administrator right, is no change.
			if r.Changed != (tt.calls > 0) {
				t.Errorf("changed %v with %d calls", r.Changed, len(tt.f.calls))
			}
		})
	}
}

// TestOtherFamilyChangedWarns: a provider that resets both families when one is set is reported.
func TestOtherFamilyChangedWarns(t *testing.T) {
	out := &bytes.Buffer{}
	task.Out = out
	t.Setenv("INPUT_ADAPTER", "Ethernet")
	t.Setenv("INPUT_SERVERS", "8.8.8.8")
	f := &fake{adapters: machine(), both: true}
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "task.logissue type=warning]the IPv6 DNS servers of Ethernet changed from 2001:db8::53") {
		t.Errorf("no warning:\n%s", out)
	}
}

func TestLogsCurrentServers(t *testing.T) {
	out := &bytes.Buffer{}
	task.Out = out
	t.Setenv("INPUT_ADAPTER", "Wi-Fi")
	if err := run(&task.Run{}, &fake{adapters: machine()}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Wi-Fi IPv4 DNS servers: from DHCP (automatic) (in use: 192.168.100.1)") {
		t.Errorf("log:\n%s", out)
	}
}
