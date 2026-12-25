// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/ready"
)

// family is an address family of an adapter's DNS settings.
type family int

const (
	v4 family = iota
	v6
)

func (f family) String() string { return [...]string{"IPv4", "IPv6"}[f] }

// maxServers caps the servers input; Windows asks the servers in turn, so a longer list only slows lookups.
const maxServers = 16

// adapter is a network adapter as the machine reports it. Static holds the servers set by hand per
// family, as Windows stores them, empty when the family takes them from DHCP; Active holds the
// servers in use, from whatever source, and is only logged.
type adapter struct {
	Alias    string
	Index    uint32
	Up       bool
	Loopback bool
	Enabled  [2]bool
	Static   [2][]string
	Active   []string
}

// dnsClient reads and writes the machine's DNS client settings.
type dnsClient interface {
	Adapters() ([]adapter, error)
	// Set sets the servers of one family of a, in order; no servers gives them back to DHCP.
	Set(a adapter, f family, servers []string) error
	// Ready fails when the agent cannot make a change; it is checked before a change, so a refused step reports none.
	Ready() error
}

// target is one family of one adapter to bring to the wanted servers.
type target struct {
	a adapter
	f family
}

func run(r *task.Run, c dnsClient) error {
	name, err := task.Required("adapter")
	if err != nil {
		return err
	}
	if err := checkAdapter(name); err != nil {
		return err
	}
	fam, err := task.Choice("addressFamily", "ipv4", "ipv6", "both")
	if err != nil {
		return err
	}
	fams := map[string][]family{"": {v4}, "ipv4": {v4}, "ipv6": {v6}, "both": {v4, v6}}[fam]
	want, err := servers(fams)
	if err != nil {
		return err
	}

	all, err := c.Adapters()
	if err != nil {
		return err
	}
	targets, err := pick(all, name, fams)
	if err != nil {
		return err
	}
	for _, t := range targets {
		have := t.a.Static[t.f]
		task.Log("%s %s DNS servers: %s (in use: %s)", t.a.Alias, t.f, show(have), list(t.a.Active))
		if slices.Equal(have, want[t.f]) {
			continue
		}
		what := fmt.Sprintf("set the %s DNS servers of %s to %s", t.f, t.a.Alias, strings.Join(want[t.f], ", "))
		if len(want[t.f]) == 0 {
			what = fmt.Sprintf("give the %s DNS servers of %s back to DHCP", t.f, t.a.Alias)
		}
		if err := ready.Change(r, what, c.Ready, func() error { return c.Set(t.a, t.f, want[t.f]) }); err != nil {
			return err
		}
	}
	if !r.Changed || r.CheckOnly {
		return nil
	}
	return verify(c, targets, want)
}

// checkAdapter accepts one adapter name or a lone *. A name is matched as written, as Windows allows
// * in names such as "Local Area Connection* 3", so it is never read as a pattern.
func checkAdapter(name string) error {
	if err := check.Line("adapter", name); err != nil {
		return err
	}
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("the input adapter is %q; an adapter name cannot start with -", name)
	}
	if len(name) > 256 {
		return fmt.Errorf("the input adapter is longer than 256 characters, the longest adapter name Windows allows")
	}
	return nil
}

// servers reads the servers input as canonical addresses per family, in order.
func servers(fams []family) ([2][]string, error) {
	var want [2][]string
	items := task.List("servers")
	if task.Input("servers") != "" && len(items) == 0 {
		return want, fmt.Errorf("the input servers holds no address; leave it empty to give the servers back to DHCP")
	}
	if len(items) > maxServers {
		return want, fmt.Errorf("the input servers holds %d addresses; give at most %d", len(items), maxServers)
	}
	seen := map[netip.Addr]bool{}
	for _, s := range items {
		a, err := netip.ParseAddr(s)
		bad := func(why string) error { return fmt.Errorf("the input servers holds %q, %s", s, why) }
		switch {
		case err != nil:
			return want, bad("which is not an IPv4 or IPv6 address; give one address per line or separate them with commas")
		case a.Zone() != "":
			return want, bad("an address with a zone; leave out the % and what follows it")
		case a.Is4In6():
			return want, bad("an IPv4 address written as IPv6; write it as an IPv4 address such as 192.0.2.1")
		case a.IsUnspecified() || a.IsMulticast() || a == netip.AddrFrom4([4]byte{255, 255, 255, 255}):
			return want, bad("which cannot be a DNS server")
		case seen[a]:
			return want, bad("more than once")
		}
		seen[a] = true
		f := v4
		if a.Is6() {
			f = v6
		}
		if !slices.Contains(fams, f) {
			return want, bad(fmt.Sprintf("an %s address, but the input addressFamily is %s; set addressFamily to both, or leave the address out", f, strings.ToLower(fams[0].String())))
		}
		want[f] = append(want[f], a.String())
	}
	if len(fams) == 2 && len(items) > 0 && (len(want[v4]) == 0 || len(want[v6]) == 0) {
		return want, fmt.Errorf("the input addressFamily is both, so the input servers needs at least one IPv4 and one IPv6 address; leave servers empty to give both back to DHCP, or set addressFamily to the one family")
	}
	return want, nil
}

// pick finds the families of the adapters to set: the named adapter, or every connected one for *.
func pick(all []adapter, name string, fams []family) ([]target, error) {
	var out []target
	if name == "*" {
		for _, a := range all {
			if !a.Up || a.Loopback {
				continue
			}
			for _, f := range fams {
				if a.Enabled[f] {
					out = append(out, target{a, f})
				}
			}
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("the input adapter is *, but no connected adapter has %s turned on", familyWords(fams))
		}
		return out, nil
	}
	a, err := find(all, name)
	if err != nil {
		return nil, err
	}
	for _, f := range fams {
		if !a.Enabled[f] {
			return nil, fmt.Errorf("the input adapter names %s, which has %s turned off; turn it on in the adapter's properties, or set addressFamily to the other family", a.Alias, f)
		}
		out = append(out, target{a, f})
	}
	return out, nil
}

// find matches name exactly, else without case as Windows does; two adapters differing only in case are refused.
func find(all []adapter, name string) (adapter, error) {
	var fold []adapter
	for _, a := range all {
		if a.Alias == name {
			return a, nil
		}
		if strings.EqualFold(a.Alias, name) {
			fold = append(fold, a)
		}
	}
	switch len(fold) {
	case 1:
		return fold[0], nil
	case 0:
	default:
		return adapter{}, fmt.Errorf("the input adapter is %q, and %d adapters have that name in different case; write it as one of them exactly", name, len(fold))
	}
	var names []string
	for _, a := range all {
		if !a.Loopback {
			names = append(names, a.Alias)
		}
	}
	sort.Strings(names)
	hint := ""
	if strings.ContainsAny(name, "*?[") && name != "*" {
		hint = " Patterns are not supported: give one adapter name, or a lone * for every connected adapter."
	}
	return adapter{}, fmt.Errorf("the input adapter is %q, but no network adapter has that name. The adapters are: %s.%s", name, strings.Join(names, ", "), hint)
}

// verify reads the adapters again after a real run, so a setting Windows did not keep fails the step,
// and warns when the family left alone changed with it.
func verify(c dnsClient, targets []target, want [2][]string) error {
	all, err := c.Adapters()
	if err != nil {
		return fmt.Errorf("read the DNS servers back: %w", err)
	}
	managed := map[uint32][2]bool{}
	for _, t := range targets {
		m := managed[t.a.Index]
		m[t.f] = true
		managed[t.a.Index] = m
	}
	for _, t := range targets {
		i := slices.IndexFunc(all, func(a adapter) bool { return a.Index == t.a.Index })
		if i < 0 {
			return fmt.Errorf("the adapter %s is gone after its DNS servers were set", t.a.Alias)
		}
		if got := all[i].Static[t.f]; !slices.Equal(got, want[t.f]) {
			return fmt.Errorf("after the change, the %s DNS servers of %s read %s, not %s", t.f, t.a.Alias, show(got), show(want[t.f]))
		}
		other := 1 - t.f
		if !managed[t.a.Index][other] && !slices.Equal(all[i].Static[other], t.a.Static[other]) {
			task.Warning(fmt.Sprintf("the %s DNS servers of %s changed from %s to %s with the %s ones", other, t.a.Alias, show(t.a.Static[other]), show(all[i].Static[other]), t.f))
			managed[t.a.Index] = [2]bool{true, true} // warn once per adapter
		}
	}
	return nil
}

func show(servers []string) string {
	if len(servers) == 0 {
		return "from DHCP (automatic)"
	}
	return strings.Join(servers, ", ")
}

func list(s []string) string {
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, ", ")
}

func familyWords(fams []family) string {
	if len(fams) == 2 {
		return "IPv4 or IPv6"
	}
	return fams[0].String()
}
