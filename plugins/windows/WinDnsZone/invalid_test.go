// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Role and Zone are the reads allowed; the fake has a file-backed primary zone.
func TestInvalidInputs(t *testing.T) {
	z := func(k, v string) map[string]string { return map[string]string{"name": "corp.test", k: v} }
	cases := []checktest.Case{
		{"name missing", map[string]string{}, "name is required"},
		{"name spaces", map[string]string{"name": "   "}, "name is required"},
		{"name newline only", map[string]string{"name": "\n"}, "name is required"},
		{"name with a new line", map[string]string{"name": "corp\ntest"}, "the input name"},
		{"name with a space", map[string]string{"name": "corp test"}, "the input name"},
		{"name starting with -", map[string]string{"name": "-corp.test"}, "the input name"},
		{"name with an empty label", map[string]string{"name": "corp..test"}, "the input name"},
		{"name only a dot", map[string]string{"name": "."}, "the input name"},
		{"name label too long", map[string]string{"name": strings.Repeat("a", 64) + ".test"}, "the input name"},
		{"name too long", map[string]string{"name": strings.Repeat("abcdefgh.", 30) + "test"}, "the input name"},
		{"name wildcard", map[string]string{"name": "*.corp.test"}, "the input name"},
		{"name path", map[string]string{"name": `..\corp`}, "the input name"},
		{"state unknown", z("state", "gone"), "the input state"},
		{"type unknown", z("type", "master"), "the input type"},
		{"replication unknown", z("replication", "all"), "the input replication"},
		{"dynamicUpdate yes", z("dynamicUpdate", "yes"), "the input dynamicUpdate"},
		{"dnsServers word", z("dnsServers", "dns.corp.test"), "the input dnsServers"},
		{"dnsServers bad octet", z("dnsServers", "10.0.0.256"), "the input dnsServers"},
		{"dnsServers network", z("dnsServers", "10.0.0.0/8"), "the input dnsServers"},
		{"forwarderTimeout word", z("forwarderTimeout", "abc"), "the input forwarderTimeout"},
		{"forwarderTimeout negative", z("forwarderTimeout", "-1"), "the input forwarderTimeout"},
		{"forwarderTimeout 16", z("forwarderTimeout", "16"), "the input forwarderTimeout"},
		{"forwarderTimeout huge", z("forwarderTimeout", "99999999999999999999"), "the input forwarderTimeout"},
		{"forwarderTimeout fraction", z("forwarderTimeout", "1.5"), "the input forwarderTimeout"},
		{"servers on a primary", map[string]string{"name": "corp.test", "type": "primary", "dnsServers": "10.0.0.1"}, "the input dnsServers"},
		{"timeout on a stub", map[string]string{"name": "corp.test", "type": "stub", "forwarderTimeout": "3"}, "the input forwarderTimeout"},
		{"secondary in AD", map[string]string{"name": "corp.test", "type": "secondary", "replication": "forest"}, "the input replication"},
		{"dynamic updates on a stub", map[string]string{"name": "corp.test", "type": "stub", "dynamicUpdate": "none"}, "the input dynamicUpdate"},
		{"secure as a zone file", map[string]string{"name": "corp.test", "replication": "none", "dynamicUpdate": "secure"}, "the input dynamicUpdate"},
		{"absent with a bad server", map[string]string{"name": "corp.test", "state": "absent", "dnsServers": "x"}, "the input dnsServers"},
		{"partition with replication", map[string]string{"name": "corp.test", "replication": "forest", "directoryPartition": "App.corp.test"}, "the input directoryPartition"},
		{"partition on a secondary", map[string]string{"name": "corp.test", "type": "secondary", "directoryPartition": "App.corp.test"}, "the input directoryPartition"},
		{"partition with a space", z("directoryPartition", "App zones"), "the input directoryPartition"},
		{"absent with a bad partition", map[string]string{"name": "corp.test", "state": "absent", "directoryPartition": "-x"}, "the input directoryPartition"},
		{"timeout on the existing primary", z("forwarderTimeout", "3"), "the input forwarderTimeout"},
		{"type change with no cmdlet", z("type", "forwarder"), "cannot become a forwarder zone"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "name " + p, Inputs: map[string]string{"name": p}, Want: "the input name"},
			checktest.Case{Name: "dnsServers " + p, Inputs: z("dnsServers", p), Want: "the input dnsServers"},
			checktest.Case{Name: "directoryPartition " + p, Inputs: z("directoryPartition", p), Want: "the input directoryPartition"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{z: fileZone()}
		err := run(r, f)
		return f.calls, err
	})
}

func FuzzInputs(f *testing.F) {
	f.Add("corp.test", "present", "primary", "forest", "secure", "", "", "")
	f.Add("partner.test", "present", "forwarder", "", "", "10.0.0.1,10.0.0.2", "5", "")
	f.Add("corp.test", "absent", "", "", "", "", "", "")
	f.Add("x;echo INJECTED", "present", "primary", "none", "secure", "$(echo INJECTED)", "-1", "App.corp.test")
	f.Add("-corp", "gone", "master", "all", "yes", "10.0.0.256", "99999999999999999999", "a\nb")
	f.Add("corp.test", "present", "secondary", "forest", "", "", "16", "`whoami`")
	f.Fuzz(func(t *testing.T, name, state, typ, repl, dyn, servers, timeout, part string) {
		task.Out = io.Discard
		in := map[string]string{"name": name, "state": state, "type": typ, "replication": repl, "dynamicUpdate": dyn,
			"dnsServers": servers, "forwarderTimeout": timeout, "directoryPartition": part}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		fk := &fake{}
		if len(name)%2 == 1 {
			fk.z = fileZone()
		}
		if err := run(&task.Run{}, fk); err != nil && len(fk.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fk.calls)
		}
	})
}
