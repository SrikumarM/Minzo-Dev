// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// raw is one rule as the firewall's COM object gives it, with its codes. Group is the name the firewall
// console shows; GroupSource is the rule's own text, such as @FirewallAPI.dll,-32752, when that differs.
type raw struct {
	Name              string `json:"name"`
	Description       string `json:"description"`
	Group             string `json:"group"`
	GroupSource       string `json:"-"`
	Enabled           bool   `json:"enabled"`
	Direction         int    `json:"direction"`
	Action            int    `json:"action"`
	Profiles          int    `json:"profiles"`
	Protocol          int    `json:"protocol"`
	LocalPorts        string `json:"localPorts"`
	RemotePorts       string `json:"remotePorts"`
	LocalAddresses    string `json:"localAddresses"`
	RemoteAddresses   string `json:"remoteAddresses"`
	IcmpTypesAndCodes string `json:"icmpTypesAndCodes"`
	ApplicationName   string `json:"applicationName"`
	ServiceName       string `json:"serviceName"`
	InterfaceTypes    string `json:"interfaceTypes"`
	EdgeTraversal     bool   `json:"edgeTraversal"`
}

// system reads every rule of the local firewall policy.
type system interface {
	Rules() ([]raw, error)
}

// rule is one rule in the result, in the words WinFirewallRule takes.
type rule struct {
	Name           string `json:"name"`
	Description    string `json:"description"`
	Group          string `json:"group"`
	Enabled        bool   `json:"enabled"`
	Direction      string `json:"direction"`
	Action         string `json:"action"`
	Profiles       string `json:"profiles"`
	Protocol       string `json:"protocol"`
	LocalPort      string `json:"localPort"`
	RemotePort     string `json:"remotePort"`
	LocalIP        string `json:"localIp"`
	RemoteIP       string `json:"remoteIp"`
	IcmpTypeCode   string `json:"icmpTypeCode"`
	Program        string `json:"program"`
	Service        string `json:"service"`
	InterfaceTypes string `json:"interfaceTypes"`
	EdgeTraversal  bool   `json:"edgeTraversal"`
}

// Codes of the firewall's COM object (icftypes.h).
var (
	directions = map[int]string{1: "in", 2: "out"}
	actions    = map[int]string{0: "block", 1: "allow"}
	protocols  = map[int]string{1: "icmpv4", 6: "tcp", 17: "udp", 58: "icmpv6", 256: "any"}
)

func named(m map[int]string, code int) string {
	if n, ok := m[code]; ok {
		return n
	}
	return strconv.Itoa(code)
}

// profiles names the profile bits as WinFirewallRule takes them: any, or some of domain, private and public.
func profiles(bits int) string {
	if bits&7 == 7 {
		return "any"
	}
	var out []string
	for i, n := range []string{"domain", "private", "public"} {
		if bits&(1<<i) != 0 {
			out = append(out, n)
		}
	}
	return strings.Join(out, ",")
}

func convert(r raw) rule {
	return rule{Name: r.Name, Description: r.Description, Group: r.Group, Enabled: r.Enabled, Direction: named(directions, r.Direction),
		Action: named(actions, r.Action), Profiles: profiles(r.Profiles), Protocol: named(protocols, r.Protocol), LocalPort: r.LocalPorts,
		RemotePort: r.RemotePorts, LocalIP: r.LocalAddresses, RemoteIP: r.RemoteAddresses, IcmpTypeCode: r.IcmpTypesAndCodes,
		Program: r.ApplicationName, Service: r.ServiceName, InterfaceTypes: r.InterfaceTypes, EdgeTraversal: r.EdgeTraversal}
}

// matcher matches a name: the wildcard's matches (* any text, ? one character) or the whole text, without case.
func matcher(pattern string) func(string) bool {
	if !strings.ContainsAny(pattern, "*?") {
		return func(s string) bool { return strings.EqualFold(s, pattern) }
	}
	re := regexp.MustCompile("(?is)^" + strings.NewReplacer(`\*`, ".*", `\?`, ".").Replace(regexp.QuoteMeta(strings.ToValidUTF8(pattern, "\uFFFD"))) + "$")
	return re.MatchString
}

type filters struct {
	name, group, direction string
	enabled                string // any, true or false
}

func readInputs() (f filters, err error) {
	for _, in := range []struct {
		name string
		v    *string
	}{{"name", &f.name}, {"group", &f.group}} {
		*in.v = task.Input(in.name)
		if err := check.Line(in.name, *in.v); err != nil {
			return f, err
		}
		if len(*in.v) > 1024 {
			return f, fmt.Errorf("the input %s is %d characters long; at most 1024", in.name, len(*in.v))
		}
	}
	if f.direction, err = task.Choice("direction", "in", "out"); err != nil {
		return f, err
	}
	if f.enabled, err = task.Choice("enabled", "any", "true", "false"); f.enabled == "" {
		f.enabled = "any"
	}
	return f, err
}

func run(s system) error {
	f, err := readInputs()
	if err != nil {
		return err
	}
	all, err := s.Rules()
	if err != nil {
		return fmt.Errorf("read the firewall rules: %w", err)
	}
	byName, byGroup := matcher(f.name), matcher(f.group)
	rules := []rule{}
	for _, r := range all {
		switch {
		case f.name != "" && !byName(r.Name),
			f.group != "" && !byGroup(r.Group) && (r.GroupSource == "" || !byGroup(r.GroupSource)),
			f.direction != "" && named(directions, r.Direction) != f.direction,
			f.enabled != "any" && strconv.FormatBool(r.Enabled) != f.enabled:
			continue
		}
		rules = append(rules, convert(r))
	}
	task.Log("Found %d of the %d firewall rules", len(rules), len(all))
	exists := len(rules) > 0
	return infoout.Write("WinFirewallRuleInfo", map[string]any{"exists": exists, "rules": rules},
		map[string]string{"exists": strconv.FormatBool(exists), "count": strconv.Itoa(len(rules))})
}
