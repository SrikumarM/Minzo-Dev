// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

type fake struct {
	rules []raw
	err   error
	calls []string
}

func (f *fake) Rules() ([]raw, error) { f.calls = append(f.calls, "Rules"); return f.rules, f.err }

func newFake() *fake {
	return &fake{rules: []raw{
		{Name: "MinzoTestRule", Group: "Minzo apps", Enabled: true, Direction: 1, Action: 1, Profiles: 0x7fffffff, Protocol: 6, LocalPorts: "8080,8443",
			RemotePorts: "*", LocalAddresses: "*", RemoteAddresses: "10.0.0.0/255.0.0.0", ApplicationName: `C:\minzo-plugin-test\app.exe`, InterfaceTypes: "All"},
		{Name: "MinzoTestBlock", Group: "Minzo apps", Enabled: false, Direction: 2, Action: 0, Profiles: 5, Protocol: 17, ServiceName: "mztest"},
		{Name: "Network Discovery (LLMNR-UDP-In)", Group: "Network Discovery", GroupSource: "@FirewallAPI.dll,-32752", Enabled: true, Direction: 1, Action: 1, Profiles: 2, Protocol: 58, IcmpTypesAndCodes: "8:*"},
		{Name: "Odd", Direction: 3, Action: 2, Protocol: 47, Profiles: 0},
	}}
}

var unescape = strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")

func runWith(t *testing.T, f *fake, inputs map[string]string) (map[string]string, string, []rule, error) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	for k, v := range inputs {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
	var out bytes.Buffer
	old := task.Out
	task.Out = &out
	defer func() { task.Out = old }()
	err := run(f)
	outs := map[string]string{}
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[k] = unescape.Replace(v)
		}
	}
	var res struct {
		Rules []rule `json:"rules"`
	}
	if p := outs["resultFile"]; p != "" {
		b, rerr := os.ReadFile(p)
		if rerr != nil || json.Unmarshal(b, &res) != nil {
			t.Fatalf("result file %s: %v", p, rerr)
		}
	}
	return outs, out.String(), res.Rules, err
}

func names(rs []rule) string {
	var n []string
	for _, r := range rs {
		n = append(n, r.Name)
	}
	return strings.Join(n, ",")
}

func TestFilters(t *testing.T) {
	all := "MinzoTestRule,MinzoTestBlock,Network Discovery (LLMNR-UDP-In),Odd"
	for _, tc := range []struct {
		in   map[string]string
		want string
	}{
		{nil, all},
		{map[string]string{"name": "minzotestrule"}, "MinzoTestRule"},
		{map[string]string{"name": "Minzo*"}, "MinzoTestRule,MinzoTestBlock"},
		{map[string]string{"name": "MinzoTest"}, ""},
		{map[string]string{"name": "Network Discovery (LLMNR-UDP-In)"}, "Network Discovery (LLMNR-UDP-In)"},
		{map[string]string{"name": "Network Discovery (*)"}, "Network Discovery (LLMNR-UDP-In)"},
		{map[string]string{"name": "Minzo[T]estRule"}, ""},
		{map[string]string{"group": "minzo apps"}, "MinzoTestRule,MinzoTestBlock"},
		{map[string]string{"group": "Network Discovery"}, "Network Discovery (LLMNR-UDP-In)"},
		{map[string]string{"group": "@FirewallAPI.dll,-32752"}, "Network Discovery (LLMNR-UDP-In)"},
		{map[string]string{"group": "Network*"}, "Network Discovery (LLMNR-UDP-In)"},
		{map[string]string{"direction": "out"}, "MinzoTestBlock"},
		{map[string]string{"direction": "IN"}, "MinzoTestRule,Network Discovery (LLMNR-UDP-In)"},
		{map[string]string{"enabled": "false"}, "MinzoTestBlock,Odd"},
		{map[string]string{"enabled": "true", "group": "Minzo apps"}, "MinzoTestRule"},
		{map[string]string{"enabled": "any", "direction": "in", "name": "Minzo*"}, "MinzoTestRule"},
		{map[string]string{"name": "x;echo INJECTED"}, ""},
	} {
		t.Run(fmt.Sprint(tc.in), func(t *testing.T) {
			outs, log, rs, err := runWith(t, newFake(), tc.in)
			if err != nil || names(rs) != tc.want {
				t.Errorf("%q, %v", names(rs), err)
			}
			if outs["exists"] != map[bool]string{true: "true", false: "false"}[tc.want != ""] || outs["json"] == "" || !strings.Contains(log, "of the 4 firewall rules") {
				t.Errorf("outputs %v log %q", outs, log)
			}
		})
	}
}

func TestConvert(t *testing.T) {
	_, _, rs, _ := runWith(t, newFake(), nil)
	want := []rule{
		{Name: "MinzoTestRule", Group: "Minzo apps", Enabled: true, Direction: "in", Action: "allow", Profiles: "any", Protocol: "tcp", LocalPort: "8080,8443",
			RemotePort: "*", LocalIP: "*", RemoteIP: "10.0.0.0/255.0.0.0", Program: `C:\minzo-plugin-test\app.exe`, InterfaceTypes: "All"},
		{Name: "MinzoTestBlock", Group: "Minzo apps", Direction: "out", Action: "block", Profiles: "domain,public", Protocol: "udp", Service: "mztest"},
		{Name: "Network Discovery (LLMNR-UDP-In)", Group: "Network Discovery", Enabled: true, Direction: "in", Action: "allow", Profiles: "private", Protocol: "icmpv6", IcmpTypeCode: "8:*"},
		{Name: "Odd", Direction: "3", Action: "2", Protocol: "47"},
	}
	for i := range want {
		if rs[i] != want[i] {
			t.Errorf("rule %d:\n got %+v\nwant %+v", i, rs[i], want[i])
		}
	}
}

func TestReadError(t *testing.T) {
	f := newFake()
	f.err = errors.New("Access is denied.")
	outs, _, _, err := runWith(t, f, nil)
	if err == nil || !strings.Contains(err.Error(), "read the firewall rules") || len(outs) != 0 {
		t.Fatal(err, outs)
	}
}
