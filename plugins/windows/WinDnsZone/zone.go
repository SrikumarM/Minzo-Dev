// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/ready"
)

// zone is a DNS Server zone as the read script reports it, with the server's own words, such as Primary,
// Forest or NonsecureAndSecure.
type zone struct {
	Name             string   `json:"name"`
	Type             string   `json:"type"`
	DsIntegrated     bool     `json:"dsIntegrated"`
	Replication      string   `json:"replication"`
	DynamicUpdate    string   `json:"dynamicUpdate"`
	Masters          []string `json:"masters"`
	ForwarderTimeout int      `json:"forwarderTimeout"`
	Reverse          bool     `json:"reverse"`
	AutoCreated      bool     `json:"autoCreated"`
	ZoneFile         string   `json:"zoneFile"`
	Partition        string   `json:"partition"`
}

// server is the DNS Server of this machine. Apply runs one DnsServer cmdlet, named by a constant of this
// file, with args named as its parameters.
type server interface {
	Role() error
	// Ready fails when the agent cannot make a change; it is checked before a change, so a refused step reports none.
	Ready() error
	Zone(name string) (*zone, error)
	Apply(cmdlet string, args map[string]any) error
}

// step is one change: a log text and the cmdlet that makes it.
type step struct {
	what, cmdlet string
	args         map[string]any
}

type inputs struct {
	name, state, typ, repl, dyn string
	part                        string // the directory partition, with repl custom
	servers                     []string
	timeout                     int
	hasTimeout                  bool
}

var (
	scopes  = map[string]string{"forest": "Forest", "domain": "Domain", "legacy": "Legacy", "custom": "Custom"}
	updates = map[string]string{"none": "None", "secure": "Secure", "nonsecureandsecure": "NonsecureAndSecure"}
	// setCmdlet is the Set- cmdlet of each zone type.
	setCmdlet = map[string]string{"primary": "Set-DnsServerPrimaryZone", "secondary": "Set-DnsServerSecondaryZone",
		"stub": "Set-DnsServerStubZone", "forwarder": "Set-DnsServerConditionalForwarderZone"}
	addCmdlet = map[string]string{"primary": "Add-DnsServerPrimaryZone", "secondary": "Add-DnsServerSecondaryZone",
		"stub": "Add-DnsServerStubZone", "forwarder": "Add-DnsServerConditionalForwarderZone"}
)

func run(r *task.Run, s server) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	if err := s.Role(); err != nil {
		return err
	}
	z, err := s.Zone(in.name)
	if err != nil {
		return err
	}
	if z == nil {
		task.Log("Zone %s: not found", in.name)
	} else {
		task.Log("Zone %s: %s, replication %s, dynamic updates %s, DNS servers %s", z.Name, z.Type, replication(z), z.DynamicUpdate, strings.Join(z.Masters, ", "))
	}
	steps, final, err := plan(in, z)
	if err != nil {
		return err
	}
	for _, st := range steps {
		if err := ready.Change(r, st.what, s.Ready, func() error { return s.Apply(st.cmdlet, st.args) }); err != nil {
			return err
		}
	}
	if final != nil {
		dyn := ""
		if final.Type == "primary" {
			dyn = strings.ToLower(final.DynamicUpdate)
		}
		task.SetOutput("zoneType", final.Type)
		task.SetOutput("replication", final.Replication)
		task.SetOutput("dynamicUpdate", dyn)
		task.SetOutput("dnsServers", strings.Join(final.Masters, ","))
		task.SetOutput("reverseLookup", strconv.FormatBool(final.Reverse))
	}
	return nil
}

// readInputs reads and checks every input, before anything is read from the server.
func readInputs() (inputs, error) {
	var in inputs
	name, err := task.Required("name")
	if err != nil {
		return in, err
	}
	if in.name, err = dnsName("name", name); err != nil {
		return in, err
	}
	if in.state, err = choice("state", "present", "present", "absent"); err != nil {
		return in, err
	}
	if in.typ, err = task.Choice("type", "primary", "secondary", "stub", "forwarder"); err != nil {
		return in, err
	}
	if in.repl, err = task.Choice("replication", "forest", "domain", "legacy", "none"); err != nil {
		return in, err
	}
	if in.dyn, err = task.Choice("dynamicUpdate", "secure", "none", "nonsecureandsecure"); err != nil {
		return in, err
	}
	for _, a := range task.List("dnsServers") {
		ip := net.ParseIP(a)
		if ip == nil {
			return in, fmt.Errorf("the input dnsServers holds %q, which is not an IP address", a)
		}
		in.servers = append(in.servers, ip.String())
	}
	if task.Input("forwarderTimeout") != "" {
		if in.timeout, err = task.Int("forwarderTimeout", 0); err != nil {
			return in, err
		}
		if in.timeout < 0 || in.timeout > 15 {
			return in, fmt.Errorf("the input forwarderTimeout is %d; give seconds from 0 to 15", in.timeout)
		}
		in.hasTimeout = true
	}
	if part := task.Input("directoryPartition"); part != "" {
		if in.part, err = dnsName("directoryPartition", part); err != nil {
			return in, err
		}
		if in.repl != "" {
			return in, fmt.Errorf("the input directoryPartition stores the zone in that partition; leave the input replication empty with it")
		}
		if in.typ == "secondary" {
			return in, fmt.Errorf("the input directoryPartition is for zones stored in Active Directory; a secondary zone is always a zone file")
		}
		in.repl = "custom"
	}
	switch {
	case len(in.servers) > 0 && in.typ == "primary":
		return in, fmt.Errorf("the input dnsServers is for secondary, stub and forwarder zones, not primary ones")
	case in.hasTimeout && in.typ != "" && in.typ != "forwarder":
		return in, fmt.Errorf("the input forwarderTimeout is for forwarder zones only")
	case in.typ == "secondary" && in.repl != "" && in.repl != "none":
		return in, fmt.Errorf("the input replication is %s, but a secondary zone is always a zone file: give none or leave it empty", in.repl)
	case in.dyn != "" && in.typ != "" && in.typ != "primary":
		return in, fmt.Errorf("the input dynamicUpdate is for primary zones only")
	case in.dyn == "secure" && in.repl == "none":
		return in, fmt.Errorf("the input dynamicUpdate secure needs a zone stored in Active Directory, not replication none")
	}
	return in, nil
}

// plan returns the changes that bring z to the inputs, and the zone as it will be (nil when absent).
// Every error comes before the first change.
func plan(in inputs, z *zone) ([]step, *zone, error) {
	name := in.name
	if in.state == "absent" {
		if z == nil {
			return nil, nil, nil
		}
		if z.AutoCreated {
			return nil, nil, fmt.Errorf("the zone %s is one the DNS Server creates itself; it cannot be removed", name)
		}
		return []step{{"remove the zone " + name, "Remove-DnsServerZone", map[string]any{"Name": name, "Force": true}}}, nil, nil
	}
	if z == nil {
		return create(in)
	}
	f := *z
	f.Type, f.Replication = strings.ToLower(z.Type), replication(z)
	part := cmp.Or(in.part, z.Partition)
	f.Masters = canonical(z.Masters)
	var steps []step
	if in.typ != "" && in.typ != f.Type {
		switch {
		case in.typ == "primary" && (f.Type == "secondary" || f.Type == "stub"):
			repl := cmp.Or(in.repl, f.Replication)
			args := map[string]any{"Name": name, "Force": true}
			storage(args, repl, part, z.ZoneFile, name)
			if f.Type == "secondary" && repl == "none" {
				args["LoadExisting"] = true // keep the records the zone file holds, not new default ones
			}
			steps = append(steps, step{fmt.Sprintf("turn the %s zone %s into a primary zone", f.Type, name), "ConvertTo-DnsServerPrimaryZone", args})
			f.Type, f.Replication, f.Masters = "primary", repl, nil
		case in.typ == "secondary" && f.Type == "primary":
			if len(in.servers) == 0 {
				return nil, nil, fmt.Errorf("the input dnsServers is needed to turn the zone %s into a secondary zone", name)
			}
			file := cmp.Or(z.ZoneFile, name+".dns")
			steps = append(steps, step{fmt.Sprintf("turn the primary zone %s into a secondary zone of %s", name, strings.Join(in.servers, ", ")),
				"ConvertTo-DnsServerSecondaryZone", map[string]any{"Name": name, "MasterServers": in.servers, "ZoneFile": file, "Force": true}})
			f.Type, f.Replication, f.Masters, f.DynamicUpdate = "secondary", "none", in.servers, ""
		default:
			return nil, nil, fmt.Errorf("the zone %s is a %s zone; it cannot become a %s zone in place. Remove it first with state absent, then create it", name, f.Type, in.typ)
		}
	}
	if in.repl != "" && (in.repl != f.Replication || in.repl == "custom" && !strings.EqualFold(in.part, z.Partition)) {
		switch f.Type {
		case "primary":
			args := map[string]any{"Name": name}
			cmdlet := "Set-DnsServerPrimaryZone"
			if in.repl == "none" || f.Replication == "none" {
				cmdlet = "ConvertTo-DnsServerPrimaryZone"
				args["Force"] = true
				storage(args, in.repl, in.part, z.ZoneFile, name)
			} else {
				scope(args, in.repl, in.part)
			}
			steps = append(steps, step{fmt.Sprintf("set the replication of the zone %s to %s %s", name, in.repl, in.part), cmdlet, args})
		case "secondary":
			return nil, nil, fmt.Errorf("the input replication is %s, but the zone %s is a secondary zone, which is always a zone file", in.repl, name)
		default:
			if in.repl == "none" {
				return nil, nil, fmt.Errorf("the %s zone %s is stored in Active Directory and cannot become a zone file in place; remove it first with state absent", f.Type, name)
			}
			args := map[string]any{"Name": name}
			scope(args, in.repl, in.part)
			steps = append(steps, step{fmt.Sprintf("set the replication of the zone %s to %s", name, in.repl), setCmdlet[f.Type], args})
		}
		f.Replication, f.Partition = in.repl, in.part
	}
	if in.dyn != "" {
		if f.Type != "primary" {
			return nil, nil, fmt.Errorf("the input dynamicUpdate is for primary zones; %s is a %s zone", name, f.Type)
		}
		if in.dyn == "secure" && f.Replication == "none" {
			return nil, nil, fmt.Errorf("the input dynamicUpdate secure needs a zone stored in Active Directory; the zone %s is a zone file", name)
		}
		if !strings.EqualFold(in.dyn, f.DynamicUpdate) {
			steps = append(steps, step{fmt.Sprintf("set dynamic updates of the zone %s to %s", name, in.dyn), "Set-DnsServerPrimaryZone",
				map[string]any{"Name": name, "DynamicUpdate": updates[in.dyn]}})
			f.DynamicUpdate = updates[in.dyn]
		}
	}
	if f.Type == "primary" && f.Replication == "none" && strings.EqualFold(f.DynamicUpdate, "Secure") {
		return nil, nil, fmt.Errorf("the zone %s takes secure dynamic updates only, which needs a zone stored in Active Directory; set the input dynamicUpdate to none or nonsecureandsecure to make it a zone file", name)
	}
	if len(in.servers) > 0 {
		if f.Type == "primary" {
			return nil, nil, fmt.Errorf("the input dnsServers is for secondary, stub and forwarder zones; %s is a primary zone", name)
		}
		// Order counts: the servers are tried in turn.
		if !slices.Equal(in.servers, f.Masters) {
			steps = append(steps, step{fmt.Sprintf("set the DNS servers of the zone %s to %s", name, strings.Join(in.servers, ", ")), setCmdlet[f.Type],
				map[string]any{"Name": name, "MasterServers": in.servers}})
			f.Masters = in.servers
		}
	}
	if in.hasTimeout {
		if f.Type != "forwarder" {
			return nil, nil, fmt.Errorf("the input forwarderTimeout is for forwarder zones; %s is a %s zone", name, f.Type)
		}
		if f.ForwarderTimeout != in.timeout {
			steps = append(steps, step{fmt.Sprintf("set the forwarder timeout of the zone %s to %d seconds", name, in.timeout), setCmdlet["forwarder"],
				map[string]any{"Name": name, "ForwarderTimeout": in.timeout}})
			f.ForwarderTimeout = in.timeout
		}
	}
	return steps, &f, nil
}

// create plans a new zone.
func create(in inputs) ([]step, *zone, error) {
	name := in.name
	if in.typ == "" {
		return nil, nil, fmt.Errorf("the input type is needed to create the zone %s", name)
	}
	if in.typ != "primary" && len(in.servers) == 0 {
		return nil, nil, fmt.Errorf("the input dnsServers is needed to create the %s zone %s", in.typ, name)
	}
	repl := cmp.Or(in.repl, "none")
	args := map[string]any{"Name": name}
	f := &zone{Name: name, Type: in.typ, Replication: repl, Partition: in.part, Masters: in.servers, Reverse: reverse(name)}
	switch in.typ {
	case "primary":
		storage(args, repl, in.part, "", name)
		f.DynamicUpdate = updates[cmp.Or(in.dyn, "none")]
		if in.dyn != "" {
			args["DynamicUpdate"] = updates[in.dyn]
		}
	case "secondary":
		args["MasterServers"], args["ZoneFile"] = in.servers, name+".dns"
	case "stub":
		args["MasterServers"] = in.servers
		storage(args, repl, in.part, "", name)
	case "forwarder":
		args["MasterServers"] = in.servers
		if repl != "none" {
			scope(args, repl, in.part)
		}
		if in.hasTimeout {
			args["ForwarderTimeout"] = in.timeout
		}
	}
	what := fmt.Sprintf("create the %s zone %s, replication %s", in.typ, name, repl)
	if len(in.servers) > 0 {
		what += ", DNS servers " + strings.Join(in.servers, ", ")
	}
	return []step{{what, addCmdlet[in.typ], args}}, f, nil
}

// storage sets where a primary or stub zone is kept: a zone file, the one it has or <name>.dns, or Active Directory.
func storage(args map[string]any, repl, part, file, name string) {
	if repl == "none" {
		args["ZoneFile"] = cmp.Or(file, name+".dns")
	} else {
		scope(args, repl, part)
	}
}

// scope sets an Active Directory replication scope, with the partition for custom.
func scope(args map[string]any, repl, part string) {
	args["ReplicationScope"] = scopes[repl]
	if repl == "custom" {
		args["DirectoryPartitionName"] = part
	}
}

// replication is the zone's replication as the input writes it: none for a zone file.
func replication(z *zone) string {
	if !z.DsIntegrated || z.Replication == "" || strings.EqualFold(z.Replication, "None") {
		return "none"
	}
	return strings.ToLower(z.Replication)
}

func reverse(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, ".in-addr.arpa") || strings.HasSuffix(n, ".ip6.arpa")
}

// canonical writes addresses one way, so a comparison does not trip on how they are written.
func canonical(addrs []string) []string {
	out := make([]string, 0, len(addrs))
	for _, a := range addrs {
		if strings.TrimSpace(a) == "" {
			continue
		}
		if ip := net.ParseIP(strings.TrimSpace(a)); ip != nil {
			a = ip.String()
		}
		out = append(out, a)
	}
	return out
}

// choice is task.Choice with a default for an empty input.
func choice(name, def string, options ...string) (string, error) {
	v, err := task.Choice(name, options...)
	if v == "" && err == nil {
		v = def
	}
	return v, err
}

var label = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_-]{0,62})$`)

// dnsName checks a DNS name of labels made of letters, digits, - and _, none starting with -, and returns it
// without a final dot.
func dnsName(input, v string) (string, error) {
	n := strings.TrimSuffix(v, ".")
	bad := len(n) == 0 || len(n) > 253
	for _, l := range strings.Split(n, ".") {
		bad = bad || !label.MatchString(l)
	}
	if bad {
		return "", fmt.Errorf("the input %s is %q, which is not a DNS name: labels of letters, digits, - and _ separated by dots, none starting with -", input, v)
	}
	return n, nil
}
