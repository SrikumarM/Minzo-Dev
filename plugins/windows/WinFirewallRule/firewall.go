// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"maps"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/ready"
)

// rule is a local firewall rule as the firewall reports it, with its settings as text, such as
// Inbound, TCP or "Domain, Private". ID is the rule's unique name; ports read Any when not limited.
type rule struct {
	ID, DisplayName, Enabled, Direction, Action, Protocol, Program, Profile, Description, Group, DisplayGroup, Service string
	LocalPort, RemotePort, LocalAddress, RemoteAddress, IcmpType                                                       []string
}

// firewall reads and writes the machine's local rules. Params are named as the parameters of
// New-NetFirewallRule and Set-NetFirewallRule, with string or []string values.
type firewall interface {
	Find(displayName string) ([]rule, error)
	Create(params map[string]any) error
	Update(id string, params map[string]any) error
	Remove(displayName string) error
	// Ready fails when the agent cannot make a change; it is checked before a change, so a refused step reports none.
	Ready() error
}

func run(r *task.Run, fw firewall) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if err := check.Line("name", name); err != nil {
		return err
	}
	state, err := choice("state", "present", "present", "absent")
	if err != nil {
		return err
	}
	// Read before the absent branch too, so a mistyped input fails the step instead of removing the rule.
	want, err := wanted()
	if err != nil {
		return err
	}
	if state == "absent" {
		have, err := fw.Find(name)
		if err != nil {
			return err
		}
		task.Log("Rules named %s: %d", name, len(have))
		if len(have) == 0 {
			return nil
		}
		return ready.Change(r, fmt.Sprintf("remove the rule %s", name), fw.Ready, func() error { return fw.Remove(name) })
	}
	have, err := fw.Find(name)
	if err != nil {
		return err
	}
	switch len(have) {
	case 0:
		task.Log("Rule %s: not found", name)
		want["DisplayName"] = name
		return ready.Change(r, "create the rule "+name, fw.Ready, func() error { return fw.Create(want) })
	case 1:
	default:
		return fmt.Errorf("%d local rules are named %s; this task manages one rule per name. Remove the extra ones, or run with state absent to remove them all", len(have), name)
	}
	h := have[0]
	task.Log("Rule %s: enabled %s, %s, %s, protocol %s, local ports %s, remote ports %s, program %s, profiles %s",
		name, h.Enabled, h.Direction, h.Action, h.Protocol, strings.Join(h.LocalPort, ","), strings.Join(h.RemotePort, ","), h.Program, h.Profile)
	set := map[string]any{}
	for k, v := range want {
		if !same(k, v, h) {
			set[k] = v
		}
	}
	if len(set) == 0 {
		return nil
	}
	var diffs []string
	for k, v := range set {
		diffs = append(diffs, fmt.Sprintf("%s to %v", k, v))
	}
	sort.Strings(diffs)
	return ready.Change(r, fmt.Sprintf("set %s on the rule %s", strings.Join(diffs, ", "), name), fw.Ready, func() error { return fw.Update(h.ID, set) })
}

// wanted reads the settings inputs as rule parameters; an optional input left empty is left out.
func wanted() (map[string]any, error) {
	enabled, set, err := task.Bool("enabled")
	if err != nil {
		return nil, err
	}
	w := map[string]any{"Enabled": map[bool]string{true: "True", false: "False"}[enabled || !set]}
	for _, c := range []struct {
		input, param, def string
		to                map[string]string
	}{
		{"direction", "Direction", "in", map[string]string{"in": "Inbound", "out": "Outbound"}},
		{"action", "Action", "allow", map[string]string{"allow": "Allow", "block": "Block"}},
		{"protocol", "Protocol", "", map[string]string{"tcp": "TCP", "udp": "UDP", "any": "Any", "icmpv4": "ICMPv4", "icmpv6": "ICMPv6"}},
	} {
		v, err := choice(c.input, c.def, slices.Sorted(maps.Keys(c.to))...)
		if err != nil {
			return nil, err
		}
		if v != "" { // an empty protocol keeps the rule's own, so a rule with ports is never set to Any
			w[c.param] = c.to[v]
		}
	}
	for _, in := range []struct{ input, param string }{{"localPort", "LocalPort"}, {"remotePort", "RemotePort"}} {
		if ports := task.List(in.input); len(ports) > 0 {
			if err := checkPorts(in.input, ports); err != nil {
				return nil, err
			}
			if p, _ := w["Protocol"].(string); p != "TCP" && p != "UDP" && !(len(ports) == 1 && strings.EqualFold(ports[0], "any")) {
				return nil, fmt.Errorf("the input %s needs protocol tcp or udp", in.input)
			}
			w[in.param] = ports
		}
	}
	for _, in := range []struct{ input, param string }{{"localIp", "LocalAddress"}, {"remoteIp", "RemoteAddress"}} {
		if addrs := task.List(in.input); len(addrs) > 0 {
			for _, a := range addrs {
				if _, err := address(a); err != nil {
					return nil, fmt.Errorf("the input %s holds %q: %w", in.input, a, err)
				}
			}
			if len(addrs) > 1 && slices.ContainsFunc(addrs, func(a string) bool { return strings.EqualFold(a, "any") }) {
				return nil, fmt.Errorf("the input %s holds any among other addresses; give any on its own", in.input)
			}
			w[in.param] = addrs
		}
	}
	if types := task.List("icmpTypeCode"); len(types) > 0 {
		for _, c := range types {
			if _, err := icmp(c); err != nil {
				return nil, fmt.Errorf("the input icmpTypeCode holds %q: %w", c, err)
			}
		}
		if p, _ := w["Protocol"].(string); p != "ICMPv4" && p != "ICMPv6" {
			return nil, fmt.Errorf("the input icmpTypeCode needs protocol icmpv4 or icmpv6")
		}
		w["IcmpType"] = types
	}
	for _, in := range []struct{ input, param string }{{"service", "Service"}, {"group", "Group"}} {
		if v := task.Input(in.input); v != "" {
			if err := check.Line(in.input, v); err != nil {
				return nil, err
			}
			w[in.param] = v
		}
	}
	profiles := task.List("profiles")
	for _, p := range profiles {
		if !slices.Contains([]string{"domain", "private", "public", "any"}, strings.ToLower(p)) {
			return nil, fmt.Errorf("the input profiles holds %q, not domain, private, public or any", p)
		}
	}
	if len(profiles) > 0 {
		w["Profile"] = profile(profiles)
	}
	if v := task.Input("program"); v != "" {
		if err := check.Line("program", v); err != nil {
			return nil, err
		}
		w["Program"] = v
	}
	if v := task.Input("description"); v != "" {
		w["Description"] = v
	}
	return w, nil
}

// checkPorts accepts ports from 1 to 65535 and ranges such as 8000-8010, or any on its own.
func checkPorts(input string, ports []string) error {
	if len(ports) == 1 && strings.EqualFold(ports[0], "any") {
		return nil
	}
	for _, p := range ports {
		lo, hi, isRange := strings.Cut(p, "-")
		a, err := strconv.Atoi(strings.TrimSpace(lo))
		b := a
		if err == nil && isRange {
			b, err = strconv.Atoi(strings.TrimSpace(hi))
		}
		if err != nil || a < 1 || b > 65535 || a > b {
			return fmt.Errorf("the input %s holds %q; give ports from 1 to 65535 or ranges such as 8000-8010, or any on its own", input, p)
		}
	}
	return nil
}

// choice is task.Choice with a default for an empty input.
func choice(name, def string, options ...string) (string, error) {
	v, err := task.Choice(name, options...)
	if v == "" && err == nil {
		v = def
	}
	return v, err
}

// profile writes profile names as the firewall does: Any, or such as "Domain, Private".
func profile(names []string) string {
	set := map[string]bool{}
	for _, n := range names {
		set[strings.ToLower(strings.TrimSpace(n))] = true
	}
	if len(set) == 0 || set["any"] || set["domain"] && set["private"] && set["public"] {
		return "Any"
	}
	var out []string
	for _, n := range []string{"Domain", "Private", "Public"} {
		if set[strings.ToLower(n)] {
			out = append(out, n)
		}
	}
	return strings.Join(out, ", ")
}

// same reports whether the rule already has the wanted value of param.
func same(param string, want any, h rule) bool {
	switch param {
	case "LocalPort":
		return sameSet(want.([]string), h.LocalPort)
	case "RemotePort":
		return sameSet(want.([]string), h.RemotePort)
	case "Profile":
		return want.(string) == profile(strings.Split(h.Profile, ","))
	case "Description":
		return want.(string) == h.Description
	case "Group":
		// A built-in rule's group reads as a resource string such as @FirewallAPI.dll,-28502; its display name matches too.
		return want.(string) == h.Group || h.Group != "" && want.(string) == h.DisplayGroup
	case "LocalAddress":
		return sameNorm(want.([]string), h.LocalAddress, address)
	case "RemoteAddress":
		return sameNorm(want.([]string), h.RemoteAddress, address)
	case "IcmpType":
		return sameNorm(want.([]string), h.IcmpType, icmp)
	}
	have := map[string]string{"Enabled": h.Enabled, "Direction": h.Direction, "Action": h.Action, "Protocol": h.Protocol, "Program": h.Program,
		"Service": h.Service}[param]
	return strings.EqualFold(want.(string), have)
}

func sameSet(a, b []string) bool {
	norm := func(s []string) []string {
		out := make([]string, len(s))
		for i, v := range s {
			out[i] = strings.ToLower(strings.TrimSpace(v))
		}
		sort.Strings(out)
		return slices.Compact(out)
	}
	return slices.Equal(norm(a), norm(b))
}

// addressWords are the keywords the firewall takes in place of addresses, by their lower-case names.
var addressWords = map[string]string{"any": "Any", "localsubnet": "LocalSubnet", "localsubnet4": "LocalSubnet4", "localsubnet6": "LocalSubnet6",
	"dns": "DNS", "dhcp": "DHCP", "wins": "WINS", "defaultgateway": "DefaultGateway", "internet": "Internet", "intranet": "Intranet",
	"intranetremoteaccess": "IntranetRemoteAccess", "playtodevice": "PlayToDevice"}

// address checks one firewall address and writes it the one way the comparison uses: a keyword, an address, a
// network as address/prefix length (also when written with a mask, as the firewall shows IPv4 networks), or a range.
func address(a string) (string, error) {
	a = strings.TrimSpace(a)
	if w, ok := addressWords[strings.ToLower(a)]; ok {
		return w, nil
	}
	if lo, hi, ok := strings.Cut(a, "-"); ok {
		l, h := net.ParseIP(strings.TrimSpace(lo)), net.ParseIP(strings.TrimSpace(hi))
		if l == nil || h == nil || (l.To4() == nil) != (h.To4() == nil) {
			return "", fmt.Errorf("give an address, a network such as 10.0.0.0/8, a range such as 10.0.0.1-10.0.0.9, or a keyword such as LocalSubnet")
		}
		return l.String() + "-" + h.String(), nil
	}
	ipText, bits, isNet := strings.Cut(a, "/")
	ip := net.ParseIP(ipText)
	if ip == nil {
		return "", fmt.Errorf("give an address, a network such as 10.0.0.0/8, a range such as 10.0.0.1-10.0.0.9, or a keyword such as LocalSubnet")
	}
	if !isNet {
		return ip.String(), nil
	}
	size := 128
	if ip.To4() != nil {
		ip, size = ip.To4(), 32
	}
	ones, err := strconv.Atoi(bits)
	if mask := net.ParseIP(bits); mask != nil && mask.To4() != nil && size == 32 {
		var b int
		if ones, b = net.IPMask(mask.To4()).Size(); b == 0 {
			return "", fmt.Errorf("the mask %s is not a network mask", bits)
		}
		err = nil
	}
	if err != nil || ones < 0 || ones > size {
		return "", fmt.Errorf("the prefix length %s is not from 0 to %d", bits, size)
	}
	if ones == size {
		return ip.String(), nil
	}
	return ip.Mask(net.CIDRMask(ones, size)).String() + "/" + strconv.Itoa(ones), nil
}

// icmp checks one ICMP type, type:code or type:* (all codes), or any, and writes it as the firewall reads it back.
func icmp(c string) (string, error) {
	c = strings.TrimSpace(c)
	if strings.EqualFold(c, "any") {
		return "Any", nil
	}
	typ, code, hasCode := strings.Cut(c, ":")
	t, err := strconv.Atoi(typ)
	if err != nil || t < 0 || t > 255 {
		return "", fmt.Errorf("give an ICMP type from 0 to 255, such as 8, or type:code such as 3:4, or type:* for every code")
	}
	if !hasCode || code == "*" {
		return strconv.Itoa(t), nil
	}
	n, err := strconv.Atoi(code)
	if err != nil || n < 0 || n > 255 {
		return "", fmt.Errorf("the code %s is not from 0 to 255 or *", code)
	}
	return fmt.Sprintf("%d:%d", t, n), nil
}

// sameNorm compares two lists as sets after norm; a value norm refuses compares as written.
func sameNorm(a, b []string, norm func(string) (string, error)) bool {
	f := func(s []string) []string {
		out := make([]string, len(s))
		for i, v := range s {
			if n, err := norm(v); err == nil {
				out[i] = n
			} else {
				out[i] = v
			}
		}
		return out
	}
	return sameSet(f(a), f(b))
}
