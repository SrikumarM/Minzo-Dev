// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Role and Records are the reads allowed; the fake holds one A record, so a run that
// got past the checks would change it.
func TestInvalidInputs(t *testing.T) {
	hostname = func() (string, error) { return "DNS01", nil }
	a := func(kv ...string) map[string]string {
		m := map[string]string{"zone": "corp.test", "name": "www", "type": "A", "value": "10.0.0.5"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []checktest.Case{
		{"zone missing", map[string]string{"name": "www", "type": "A", "value": "10.0.0.5"}, "zone is required"},
		{"zone spaces", a("zone", "   "), "zone is required"},
		{"zone newline only", a("zone", "\n"), "zone is required"},
		{"zone with a new line", a("zone", "corp\ntest"), "the input zone"},
		{"zone starting with -", a("zone", "-corp.test"), "the input zone"},
		{"zone wildcard", a("zone", "*.corp.test"), "the input zone"},
		{"zone path", a("zone", `..\corp`), "the input zone"},
		{"name missing", a("name", ""), "name is required"},
		{"name with a space", a("name", "w w"), "the input name"},
		{"name starting with -", a("name", "-www"), "the input name"},
		{"name wildcard inside", a("name", "a.*"), "the input name"},
		{"name half wildcard", a("name", "*x"), "the input name"},
		{"name label too long", a("name", strings.Repeat("a", 64)), "the input name"},
		{"type missing", a("type", ""), "the input type is required"},
		{"type unknown", a("type", "SOA"), "the input type"},
		{"state unknown", a("state", "gone"), "the input state"},
		{"present without a value", a("value", ""), "the input value is required"},
		{"present with blank lines only", a("value", "\n \n"), "the input value is required"},
		{"A with a bad octet", a("value", "10.0.0.256"), "the input value"},
		{"A with IPv6", a("value", "fd00::1"), "the input value"},
		{"A with a network", a("value", "10.0.0.0/8"), "the input value"},
		{"A with a tab", a("value", "10.0.\t0.5"), "the input value"},
		{"AAAA with IPv4", a("type", "AAAA", "value", "10.0.0.5"), "the input value"},
		{"CNAME with a space", a("type", "CNAME", "value", "web corp"), "the input value"},
		{"CNAME twice", a("type", "CNAME", "value", "a.corp.test\nb.corp.test"), "a CNAME record has one"},
		{"PTR with an address", a("type", "PTR", "value", "-x.corp.test"), "the input value"},
		{"DHCID not base64", a("type", "DHCID", "value", "!!!"), "the input value"},
		{"TXT with a control character", a("type", "TXT", "value", "a\x01b"), "the input value"},
		{"ttl word", a("ttl", "abc"), "the input ttl"},
		{"ttl 0", a("ttl", "0"), "the input ttl"},
		{"ttl negative", a("ttl", "-1"), "the input ttl"},
		{"ttl over a year", a("ttl", "31557601"), "the input ttl"},
		{"allowUpdateAny yes", a("allowUpdateAny", "yes"), "the input allowUpdateAny"},
		{"ttl huge", a("ttl", "99999999999999999999"), "the input ttl"},
		{"priority on A", a("priority", "10"), "the input priority"},
		{"weight on MX", a("type", "MX", "value", "mail.corp.test", "priority", "10", "weight", "5"), "the input weight"},
		{"port on TXT", a("type", "TXT", "value", "x", "port", "80"), "the input port"},
		{"MX without priority", a("type", "MX", "value", "mail.corp.test"), "the input priority"},
		{"SRV without port", a("type", "SRV", "value", "dc1.corp.test", "priority", "0", "weight", "100"), "the input port"},
		{"SRV without weight", a("type", "SRV", "value", "dc1.corp.test", "priority", "0", "port", "389"), "the input weight"},
		{"priority too big", a("type", "MX", "value", "mail.corp.test", "priority", "65536"), "the input priority"},
		{"priority negative", a("type", "MX", "value", "mail.corp.test", "priority", "-1"), "the input priority"},
		{"port word", a("type", "SRV", "value", "dc1.corp.test", "priority", "0", "weight", "1", "port", "ldap"), "the input port"},
		{"aging yes", a("aging", "yes"), "the input aging"},
		{"zoneScope with a space", a("zoneScope", "in side"), "the input zoneScope"},
		{"zoneScope starting with -", a("zoneScope", "-x"), "the input zoneScope"},
		{"computerName remote", a("computerName", "dns02"), "the input computerName"},
		{"absent with a bad value", a("state", "absent", "value", "nope"), "the input value"},
		{"absent with a bad ttl", a("state", "absent", "ttl", "x"), "the input ttl"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases,
			checktest.Case{Name: "zone " + p, Inputs: a("zone", p), Want: "the input zone"},
			checktest.Case{Name: "name " + p, Inputs: a("name", p), Want: "the input name"},
			checktest.Case{Name: "value " + p, Inputs: a("value", p), Want: "the input value"},
			checktest.Case{Name: "CNAME " + p, Inputs: a("type", "CNAME", "value", p), Want: "the input value"},
			checktest.Case{Name: "zoneScope " + p, Inputs: a("zoneScope", p), Want: "the input zoneScope"},
			checktest.Case{Name: "computerName " + p, Inputs: a("computerName", p), Want: "the input computerName"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{recs: []record{rec("10.0.0.9", 0, 0, 0, 3600, false)}}
		err := run(r, f)
		return f.calls, err
	})
}

func FuzzInputs(f *testing.F) {
	f.Add("corp.test", "www", "A", "10.0.0.5\n10.0.0.6", "present", "300", "", "")
	f.Add("corp.test", "_ldap._tcp", "SRV", "dc1.corp.test", "present", "", "0", "true")
	f.Add("corp.test", "@", "MX", "mail.corp.test", "absent", "", "10", "")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "A", "`whoami`", "present", "-1", "", "yes")
	f.Add("-corp", "*x", "SOA", "a\nb", "gone", "99999999999999999999", "65536", "1")
	f.Add("corp.test", "www", "CNAME", "a.corp.test\nb.corp.test", "present", "0", "x", "")
	f.Fuzz(func(t *testing.T, zone, name, typ, value, state, ttl, prio, aging string) {
		task.Out = io.Discard
		in := map[string]string{"zone": zone, "name": name, "type": typ, "value": value, "state": state, "ttl": ttl, "priority": prio, "aging": aging}
		if typ == "SRV" {
			in["weight"], in["port"] = "1", "389"
		}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		fk := &fake{recs: []record{rec("10.0.0.9", 0, 0, 0, 3600, false)}}
		if err := run(&task.Run{}, fk); err != nil && len(fk.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fk.calls)
		}
	})
}
