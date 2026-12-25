// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fuzzInputs are the inputs FuzzInputs sets, in the order of its string arguments.
var fuzzInputs = []string{"name", "state", "enabled", "direction", "action", "protocol", "localPort", "remotePort",
	"localIp", "remoteIp", "icmpTypeCode", "service", "group", "program", "profiles", "description"}

// FuzzInputs: no panic, and a check-only run makes no Create, Update or Remove call, whether the firewall holds
// no rule of the name, one, or two.
func FuzzInputs(f *testing.F) {
	for _, s := range [][16]string{
		{"Web", "", "", "", "", "tcp", "80,443", "", "", "", "", "", "", "", "", ""},
		{"Web", "present", "false", "out", "block", "udp", "8000-8010", "any", "10.0.0.0/8", "LocalSubnet,192.168.1.5", "", "W3SVC", "apps", `C:\app.exe`, "domain,private", "site"},
		{"Ping", "", "", "in", "", "icmpv4", "", "", "fe80::1-fe80::9", "any", "8:0,0", "", "", "", "public", ""},
		{"Web", "absent", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
		{"Web", "removed", "yes", "both", "deny", "icmp", "0,65536,80-", "100-50", "10.0.0.256", "any,10.0.0.1", "256:x", "a\nb", "a\nb", "a\nb", "home", ""},
		{"x';Write-Output INJECTED;'", "", "", "", "", "tcp", "80;Write-Output INJECTED", "", "$(Write-Output INJECTED)", "-x", "", "", "", "", "", "%COMSPEC%"},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7], s[8], s[9], s[10], s[11], s[12], s[13], s[14], s[15], uint8(1), false)
	}
	f.Fuzz(func(t *testing.T, name, state, enabled, direction, action, protocol, localPort, remotePort, localIp, remoteIp,
		icmpTypeCode, service, group, program, profiles, description string, have uint8, checkOnly bool) {
		task.Out = io.Discard
		for i, v := range []string{name, state, enabled, direction, action, protocol, localPort, remotePort, localIp, remoteIp,
			icmpTypeCode, service, group, program, profiles, description} {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+task.EnvName(fuzzInputs[i]), v)
		}
		fk := &fake{rules: [][]rule{nil, {withAddr(web)}, {web, web}}[have%3]}
		run(&task.Run{CheckOnly: checkOnly}, fk)
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("a check-only run made the calls %q", fk.calls)
		}
	})
}
