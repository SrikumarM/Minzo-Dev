// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Role and Find are the reads allowed; the fake holds a lease of the client, so a run that got
// past the checks would turn it into a reservation.
func TestInvalidInputs(t *testing.T) {
	hostname = func() (string, error) { return "DHCP01", nil }
	m := func(kv ...string) map[string]string {
		in := map[string]string{"mac": pc1}
		for i := 0; i < len(kv); i += 2 {
			in[kv[i]] = kv[i+1]
		}
		return in
	}
	cases := []checktest.Case{
		{"nothing given", map[string]string{}, "the input ip or mac is required"},
		{"mac spaces", map[string]string{"mac": "   "}, "the input ip or mac is required"},
		{"mac newline only", map[string]string{"mac": "\n"}, "the input ip or mac is required"},
		{"mac short", m("mac", "00-15-5d-01-02"), "the input mac"},
		{"mac long", m("mac", "00-15-5d-01-02-03-04"), "the input mac"},
		{"mac not hex", m("mac", "zz-15-5d-01-02-03"), "the input mac"},
		{"mac with a new line", m("mac", "00-15-5d\n01-02-03"), "the input mac"},
		{"ip word", m("ip", "pc1"), "the input ip"},
		{"ip bad octet", m("ip", "192.168.1.256"), "the input ip"},
		{"ip IPv6", m("ip", "fd00::1"), "the input ip"},
		{"ip network", m("ip", "192.168.1.0/24"), "the input ip"},
		{"ip mapped IPv6", m("ip", "::ffff:192.168.1.50"), "the input ip"},
		{"scopeId word", m("scopeId", "lab"), "the input scopeId"},
		{"type unknown", m("type", "static"), "the input type"},
		{"state unknown", m("state", "released"), "the input state"},
		{"dnsRegtype unknown", m("type", "lease", "dnsRegtype", "ptr"), "the input dnsRegtype"},
		{"duration word", m("type", "lease", "duration", "abc"), "the input duration"},
		{"duration 0", m("type", "lease", "duration", "0"), "the input duration"},
		{"duration negative", m("type", "lease", "duration", "-1"), "the input duration"},
		{"duration too long", m("type", "lease", "duration", "3651"), "the input duration"},
		{"duration huge", m("type", "lease", "duration", "99999999999999999999"), "the input duration"},
		{"duration on a reservation", m("duration", "8"), "the input duration"},
		{"dnsHostname on a reservation", m("dnsHostname", "pc1.corp.test"), "the input dnsHostname"},
		{"dnsRegtype on a reservation", m("dnsRegtype", "a"), "the input dnsRegtype"},
		{"reservationName on a lease", m("type", "lease", "reservationName", "pc1"), "the input reservationName"},
		{"dnsHostname with a space", m("type", "lease", "dnsHostname", "pc 1"), "the input dnsHostname"},
		{"dnsHostname starting with -", m("type", "lease", "dnsHostname", "-pc1"), "the input dnsHostname"},
		{"reservationName with a new line", m("reservationName", "pc1\nx"), "the input reservationName"},
		{"description with a tab", m("description", "a\tb"), "the input description"},
		{"computerName remote", m("computerName", "dhcp02"), "the input computerName"},
		{"computerName remote FQDN", m("computerName", "dhcp02.corp.test"), "the input computerName"},
		{"computerName new line", m("computerName", "DHCP01\nx"), "the input computerName"},
		{"absent with a remote computer", m("state", "absent", "computerName", "dhcp02"), "the input computerName"},
		{"absent with a bad ip", m("state", "absent", "ip", "x"), "the input ip"},
		{"absent with a bad duration", m("state", "absent", "type", "lease", "duration", "x"), "the input duration"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases,
			checktest.Case{Name: "mac " + p, Inputs: m("mac", p), Want: "the input mac"},
			checktest.Case{Name: "ip " + p, Inputs: m("ip", p), Want: "the input ip"},
			checktest.Case{Name: "computerName " + p, Inputs: m("computerName", p), Want: "the input computerName"},
			checktest.Case{Name: "scopeId " + p, Inputs: m("scopeId", p), Want: "the input scopeId"},
			checktest.Case{Name: "dnsHostname " + p, Inputs: m("type", "lease", "dnsHostname", p), Want: "the input dnsHostname"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{entries: []entry{lease50}}
		err := run(r, f)
		return f.calls, err
	})
}

// TestPayloadsStayData: a name or description reaches PowerShell only as data, so a payload is passed as written.
func TestPayloadsStayData(t *testing.T) {
	task.Out = io.Discard
	for _, p := range []string{"x';Write-Output INJECTED;'", "$(Write-Output INJECTED)", "x|Write-Output INJECTED", "-x"} {
		setInputs(t, map[string]string{"mac": pc1, "reservationName": p, "description": p})
		f := &fake{entries: []entry{lease50}}
		if err := run(&task.Run{}, f); err != nil || len(f.calls) != 1 || !strings.Contains(f.calls[0], "Name="+p+" ") {
			t.Errorf("payload %q: calls %q err %v", p, f.calls, err)
		}
	}
}

func FuzzInputs(f *testing.F) {
	f.Add(pc1, "192.168.1.50", "192.168.1.0", "reservation", "present", "pc1", "", "")
	f.Add("00:15:5d:01:02:03", "", "", "lease", "present", "", "8", "aptr")
	f.Add("", "192.168.1.50", "", "", "absent", "", "", "")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "`whoami`", "static", "gone", "a\nb", "-1", "ptr")
	f.Add("-x", "192.168.1.256", "fd00::1", "lease", "present", "pc1", "99999999999999999999", "noreg")
	f.Fuzz(func(t *testing.T, mac, ip, scope, typ, state, name, duration, reg string) {
		task.Out = io.Discard
		in := map[string]string{"mac": mac, "ip": ip, "scopeId": scope, "type": typ, "state": state, "reservationName": name, "duration": duration, "dnsRegtype": reg}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		fk := &fake{entries: []entry{lease50, resv60}}
		if err := run(&task.Run{}, fk); err != nil && len(fk.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fk.calls)
		}
	})
}
