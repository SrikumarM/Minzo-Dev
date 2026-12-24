// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// rule is a local firewall rule as the firewall reports it, with its settings as text, such as
// Inbound, TCP or "Domain, Private". ID is the rule's unique name; ports read Any when not limited.
type rule struct {
	ID, DisplayName, Enabled, Direction, Action, Protocol, Program, Profile, Description string
	LocalPort, RemotePort                                                                []string
}

// firewall reads and writes the machine's local rules. Params are named as the parameters of
// New-NetFirewallRule and Set-NetFirewallRule, with string or []string values.
type firewall interface {
	Find(displayName string) ([]rule, error)
	Create(params map[string]any) error
	Update(id string, params map[string]any) error
	Remove(displayName string) error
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
		return r.Change(fmt.Sprintf("remove the rule %s", name), func() error { return fw.Remove(name) })
	}
	have, err := fw.Find(name)
	if err != nil {
		return err
	}
	switch len(have) {
	case 0:
		task.Log("Rule %s: not found", name)
		want["DisplayName"] = name
		return r.Change("create the rule "+name, func() error { return fw.Create(want) })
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
	return r.Change(fmt.Sprintf("set %s on the rule %s", strings.Join(diffs, ", "), name), func() error { return fw.Update(h.ID, set) })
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
		{"protocol", "Protocol", "", map[string]string{"tcp": "TCP", "udp": "UDP", "any": "Any"}},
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
			if p, _ := w["Protocol"].(string); (p == "" || p == "Any") && !(len(ports) == 1 && strings.EqualFold(ports[0], "any")) {
				return nil, fmt.Errorf("the input %s needs protocol tcp or udp", in.input)
			}
			w[in.param] = ports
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
	}
	have := map[string]string{"Enabled": h.Enabled, "Direction": h.Direction, "Action": h.Action, "Protocol": h.Protocol, "Program": h.Program}[param]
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
