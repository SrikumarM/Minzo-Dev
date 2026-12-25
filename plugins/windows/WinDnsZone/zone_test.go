// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

type fake struct {
	z        *zone
	roleErr  error
	readyErr error
	reads    int
	calls    []string
}

func (f *fake) Role() error  { return f.roleErr }
func (f *fake) Ready() error { return f.readyErr }
func (f *fake) Zone(string) (*zone, error) {
	f.reads++
	return f.z, nil
}
func (f *fake) Apply(cmdlet string, args map[string]any) error {
	f.calls = append(f.calls, cmdlet+" "+show(args))
	return nil
}

// show writes args in a stable order.
func show(p map[string]any) string {
	var s []string
	for k, v := range p {
		s = append(s, fmt.Sprintf("%s=%v", k, v))
	}
	sort.Strings(s)
	return strings.Join(s, " ")
}

var inputNames = []string{"name", "state", "type", "replication", "dynamicUpdate", "dnsServers", "forwarderTimeout", "directoryPartition"}

// setInputs sets every input, empty when in leaves it out, so no value leaks from the test before.
func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, n := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(n), in[n])
	}
}

func fileZone() *zone {
	return &zone{Name: "corp.test", Type: "Primary", Replication: "None", DynamicUpdate: "None", ZoneFile: "corp.test.dns"}
}

func adZone() *zone {
	return &zone{Name: "corp.test", Type: "Primary", DsIntegrated: true, Replication: "Forest", DynamicUpdate: "Secure"}
}

func forwarder() *zone {
	return &zone{Name: "partner.test", Type: "Forwarder", Replication: "None", Masters: []string{"10.0.0.1", "10.0.0.2"}, ForwarderTimeout: 5}
}

func TestRun(t *testing.T) {
	cases := []struct {
		name  string
		z     *zone
		in    map[string]string
		calls []string
		err   string
	}{
		{"create primary as a zone file", nil, map[string]string{"type": "primary"},
			[]string{"Add-DnsServerPrimaryZone Name=corp.test ZoneFile=corp.test.dns"}, ""},
		{"create primary in the forest", nil, map[string]string{"type": "primary", "replication": "forest", "dynamicUpdate": "secure"},
			[]string{"Add-DnsServerPrimaryZone DynamicUpdate=Secure Name=corp.test ReplicationScope=Forest"}, ""},
		{"create secondary", nil, map[string]string{"type": "secondary", "dnsServers": "10.0.0.1, 10.0.0.2"},
			[]string{"Add-DnsServerSecondaryZone MasterServers=[10.0.0.1 10.0.0.2] Name=corp.test ZoneFile=corp.test.dns"}, ""},
		{"create stub in the domain", nil, map[string]string{"type": "stub", "dnsServers": "10.0.0.1", "replication": "domain"},
			[]string{"Add-DnsServerStubZone MasterServers=[10.0.0.1] Name=corp.test ReplicationScope=Domain"}, ""},
		{"create forwarder", nil, map[string]string{"type": "forwarder", "dnsServers": "10.0.0.1", "forwarderTimeout": "3"},
			[]string{"Add-DnsServerConditionalForwarderZone ForwarderTimeout=3 MasterServers=[10.0.0.1] Name=corp.test"}, ""},
		{"create without a type", nil, map[string]string{}, nil, "the input type is needed"},
		{"create secondary without servers", nil, map[string]string{"type": "secondary"}, nil, "the input dnsServers is needed"},
		{"create forwarder without servers", nil, map[string]string{"type": "forwarder"}, nil, "the input dnsServers is needed"},
		{"primary as wanted", fileZone(), map[string]string{"type": "primary", "replication": "none", "dynamicUpdate": "none"}, nil, ""},
		{"primary, nothing given", fileZone(), map[string]string{}, nil, ""},
		{"AD primary as wanted", adZone(), map[string]string{"type": "primary", "replication": "forest", "dynamicUpdate": "secure"}, nil, ""},
		{"file to AD", fileZone(), map[string]string{"replication": "forest"},
			[]string{"ConvertTo-DnsServerPrimaryZone Force=true Name=corp.test ReplicationScope=Forest"}, ""},
		{"AD to file", adZone(), map[string]string{"replication": "none", "dynamicUpdate": "none"},
			[]string{"ConvertTo-DnsServerPrimaryZone Force=true Name=corp.test ZoneFile=corp.test.dns",
				"Set-DnsServerPrimaryZone DynamicUpdate=None Name=corp.test"}, ""},
		{"AD to file while secure", adZone(), map[string]string{"replication": "none"}, nil, "needs a zone stored in Active Directory"},
		{"forest to domain", adZone(), map[string]string{"replication": "domain"},
			[]string{"Set-DnsServerPrimaryZone Name=corp.test ReplicationScope=Domain"}, ""},
		{"dynamic updates", fileZone(), map[string]string{"dynamicUpdate": "nonsecureandsecure"},
			[]string{"Set-DnsServerPrimaryZone DynamicUpdate=NonsecureAndSecure Name=corp.test"}, ""},
		{"secure on a zone file", fileZone(), map[string]string{"dynamicUpdate": "secure"}, nil, "needs a zone stored in Active Directory"},
		{"secondary to primary", &zone{Name: "corp.test", Type: "Secondary", Masters: []string{"10.0.0.1"}, ZoneFile: "old.dns"}, map[string]string{"type": "primary"},
			[]string{"ConvertTo-DnsServerPrimaryZone Force=true LoadExisting=true Name=corp.test ZoneFile=old.dns"}, ""},
		{"stub to AD primary", &zone{Name: "corp.test", Type: "Stub", Masters: []string{"10.0.0.1"}}, map[string]string{"type": "primary", "replication": "forest"},
			[]string{"ConvertTo-DnsServerPrimaryZone Force=true Name=corp.test ReplicationScope=Forest"}, ""},
		{"primary to secondary", fileZone(), map[string]string{"type": "secondary", "dnsServers": "10.0.0.9"},
			[]string{"ConvertTo-DnsServerSecondaryZone Force=true MasterServers=[10.0.0.9] Name=corp.test ZoneFile=corp.test.dns"}, ""},
		{"primary to secondary without servers", fileZone(), map[string]string{"type": "secondary"}, nil, "the input dnsServers is needed"},
		{"forwarder to primary", forwarder(), map[string]string{"type": "primary"}, nil, "cannot become a primary zone in place"},
		{"primary to stub", fileZone(), map[string]string{"type": "stub", "dnsServers": "10.0.0.1"}, nil, "cannot become a stub zone in place"},
		{"forwarder as wanted", forwarder(), map[string]string{"type": "forwarder", "dnsServers": "10.0.0.1,10.0.0.2", "forwarderTimeout": "5"}, nil, ""},
		{"forwarder servers in another order", forwarder(), map[string]string{"dnsServers": "10.0.0.2,10.0.0.1"},
			[]string{"Set-DnsServerConditionalForwarderZone MasterServers=[10.0.0.2 10.0.0.1] Name=partner.test"}, ""},
		{"forwarder timeout", forwarder(), map[string]string{"forwarderTimeout": "0"},
			[]string{"Set-DnsServerConditionalForwarderZone ForwarderTimeout=0 Name=partner.test"}, ""},
		{"forwarder into AD", forwarder(), map[string]string{"replication": "forest"},
			[]string{"Set-DnsServerConditionalForwarderZone Name=partner.test ReplicationScope=Forest"}, ""},
		{"AD stub to a file", &zone{Name: "corp.test", Type: "Stub", DsIntegrated: true, Replication: "Domain"}, map[string]string{"replication": "none"}, nil,
			"cannot become a zone file in place"},
		{"secondary into AD", &zone{Name: "corp.test", Type: "Secondary"}, map[string]string{"replication": "forest"}, nil, "always a zone file"},
		{"timeout on a primary zone", fileZone(), map[string]string{"forwarderTimeout": "3"}, nil, "the input forwarderTimeout"},
		{"servers on a primary zone", fileZone(), map[string]string{"dnsServers": "10.0.0.1"}, nil, "the input dnsServers"},
		{"dynamic updates on a forwarder", forwarder(), map[string]string{"dynamicUpdate": "none"}, nil, "the input dynamicUpdate"},
		{"IPv6 servers written two ways", &zone{Name: "corp.test", Type: "Secondary", Masters: []string{"fd00:0:0:0:0:0:0:1"}}, map[string]string{"dnsServers": "fd00::1"}, nil, ""},
		{"remove", fileZone(), map[string]string{"state": "absent"}, []string{"Remove-DnsServerZone Force=true Name=corp.test"}, ""},
		{"remove a missing zone", nil, map[string]string{"state": "absent"}, nil, ""},
		{"remove an automatic zone", &zone{Name: "0.in-addr.arpa", Type: "Primary", AutoCreated: true}, map[string]string{"state": "absent"}, nil, "cannot be removed"},
		{"create in a partition", nil, map[string]string{"type": "primary", "directoryPartition": "AppZones.corp.test"},
			[]string{"Add-DnsServerPrimaryZone DirectoryPartitionName=AppZones.corp.test Name=corp.test ReplicationScope=Custom"}, ""},
		{"forest to a partition", adZone(), map[string]string{"directoryPartition": "AppZones.corp.test"},
			[]string{"Set-DnsServerPrimaryZone DirectoryPartitionName=AppZones.corp.test Name=corp.test ReplicationScope=Custom"}, ""},
		{"file to a partition", fileZone(), map[string]string{"directoryPartition": "AppZones.corp.test"},
			[]string{"ConvertTo-DnsServerPrimaryZone DirectoryPartitionName=AppZones.corp.test Force=true Name=corp.test ReplicationScope=Custom"}, ""},
		{"in the partition already", &zone{Name: "corp.test", Type: "Primary", DsIntegrated: true, Replication: "Custom", Partition: "appzones.corp.test", DynamicUpdate: "Secure"},
			map[string]string{"directoryPartition": "AppZones.corp.test"}, nil, ""},
		{"another partition", &zone{Name: "corp.test", Type: "Primary", DsIntegrated: true, Replication: "Custom", Partition: "Old.corp.test", DynamicUpdate: "Secure"},
			map[string]string{"directoryPartition": "AppZones.corp.test"},
			[]string{"Set-DnsServerPrimaryZone DirectoryPartitionName=AppZones.corp.test Name=corp.test ReplicationScope=Custom"}, ""},
		{"stub in a partition to primary", &zone{Name: "corp.test", Type: "Stub", DsIntegrated: true, Replication: "Custom", Partition: "Old.corp.test"},
			map[string]string{"type": "primary"},
			[]string{"ConvertTo-DnsServerPrimaryZone DirectoryPartitionName=Old.corp.test Force=true Name=corp.test ReplicationScope=Custom"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			task.Out = io.Discard
			in := map[string]string{"name": "corp.test"}
			if c.z != nil && c.z.Type == "Forwarder" {
				in["name"] = "partner.test"
			}
			for k, v := range c.in {
				in[k] = v
			}
			setInputs(t, in)
			for _, checkOnly := range []bool{false, true} {
				f := &fake{z: c.z}
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, f)
				if c.err != "" {
					if err == nil || !strings.Contains(err.Error(), c.err) {
						t.Fatalf("err %v, want %q", err, c.err)
					}
					if len(f.calls) > 0 || r.Changed {
						t.Fatalf("calls %q after an error", f.calls)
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
				if strings.Join(f.calls, "\n") != strings.Join(want, "\n") {
					t.Fatalf("checkOnly %v: calls\n%s\nwant\n%s", checkOnly, strings.Join(f.calls, "\n"), strings.Join(want, "\n"))
				}
				if r.Changed != (len(c.calls) > 0) {
					t.Fatalf("checkOnly %v: changed %v", checkOnly, r.Changed)
				}
			}
		})
	}
}

func TestRoleMissing(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"name": "corp.test", "type": "primary"})
	f := &fake{roleErr: errors.New("this task needs the DNS Server role")}
	if err := run(&task.Run{CheckOnly: true}, f); err == nil || !strings.Contains(err.Error(), "needs the DNS Server role") || f.reads > 0 {
		t.Fatalf("err %v, reads %d", err, f.reads)
	}
}

func TestOutputs(t *testing.T) {
	var b strings.Builder
	task.Out = &b
	setInputs(t, map[string]string{"name": "5.168.192.in-addr.arpa", "type": "primary", "replication": "domain"})
	if err := run(&task.Run{}, &fake{}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"variable=zoneType;isOutput=true]primary", "variable=replication;isOutput=true]domain",
		"variable=dynamicUpdate;isOutput=true]none", "variable=reverseLookup;isOutput=true]true"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, b.String())
		}
	}
}

// TestScriptCoversCmdlets: every cmdlet a plan can name has its own branch in the apply script.
func TestScriptCoversCmdlets(t *testing.T) {
	all := []string{"ConvertTo-DnsServerPrimaryZone", "ConvertTo-DnsServerSecondaryZone", "Remove-DnsServerZone"}
	for _, m := range []map[string]string{setCmdlet, addCmdlet} {
		for _, c := range m {
			all = append(all, c)
		}
	}
	for _, c := range all {
		if !strings.Contains(applyScript, "'"+c+"' { "+c+" @a }") {
			t.Errorf("the apply script has no branch for %s", c)
		}
	}
	for _, s := range []string{readScript, applyScript} {
		if strings.Contains(s, "$env:") || strings.Contains(s, "Invoke-Expression") {
			t.Errorf("a script reads the environment or runs text as code:\n%s", s)
		}
	}
}

// TestNotAdmin: an agent that is not an administrator fails before the change, so the step reports none;
// checkOnly still reports it.
func TestNotAdmin(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"name": "corp.test", "type": "primary"})
	notAdmin := errors.New("changing DNS zones needs an agent running as administrator")
	f := &fake{readyErr: notAdmin}
	r := &task.Run{}
	if err := run(r, f); !errors.Is(err, notAdmin) || r.Changed || len(f.calls) > 0 {
		t.Errorf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, f); err != nil || !r.Changed {
		t.Errorf("checkOnly: err %v, changed %v", err, r.Changed)
	}
}
