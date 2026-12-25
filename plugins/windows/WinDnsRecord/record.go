// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/ready"
)

// record is one record as the read script reports it. Key is the script's own text for it, which the
// changes use to pick it again.
type record struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Priority int    `json:"priority"`
	Weight   int    `json:"weight"`
	Port     int    `json:"port"`
	TTL      int    `json:"ttl"`
	Aged     bool   `json:"aged"`
}

// spec is a record to add.
type spec struct {
	Value    string `json:"value"`
	Priority int    `json:"priority"`
	Weight   int    `json:"weight"`
	Port     int    `json:"port"`
}

// addOptions are the settings of records being added.
type addOptions struct {
	TTL                 int
	Aging, AnyCanUpdate bool
}

// rrset names the records of one name and type: Name is relative to the zone, @ for the zone itself.
type rrset struct{ Zone, Scope, Name, Type string }

// server is the DNS Server of this machine.
type server interface {
	Role() error
	// Ready fails when the agent cannot make a change; it is checked before a change, so a refused step reports none.
	Ready() error
	Records(s rrset) ([]record, error)
	Add(s rrset, recs []spec, opt addOptions) error
	Remove(s rrset, keys []string) error
	SetTTL(s rrset, keys []string, ttl int) error
}

type inputs struct {
	set                   rrset
	state                 string
	values                []spec
	ttl                   int // 0 when not given
	aging, agingSet       bool
	anyCanUpdate          bool
	priority, weight, prt int
}

// hostTypes hold a host name as their value.
var hostTypes = []string{"CNAME", "MX", "NS", "PTR", "SRV"}

func run(r *task.Run, s server) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	if err := s.Role(); err != nil {
		return err
	}
	have, err := s.Records(in.set)
	if err != nil {
		return err
	}
	where := fmt.Sprintf("%s %s in %s", in.set.Type, in.set.Name, in.set.Zone)
	if in.set.Scope != "" {
		where += " (scope " + in.set.Scope + ")"
	}
	task.Log("Records %s: %d", where, len(have))
	for _, h := range have {
		task.Log("  %s, ttl %d, aging %v", show(in.set.Type, spec{h.Value, h.Priority, h.Weight, h.Port}), h.TTL, h.Aged)
	}
	want := map[string]spec{}
	for _, v := range in.values {
		want[key(in.set.Type, v)] = v
	}
	// stale are records of values not wanted; again are records added again with their new aging.
	var stale, again drops
	if in.state == "absent" {
		for _, h := range have {
			if _, ok := want[key(in.set.Type, spec{h.Value, h.Priority, h.Weight, h.Port})]; ok || len(in.values) == 0 {
				stale.drop(h)
			}
		}
		return stale.step(r, s, in.set, where)
	}
	var add []spec
	var ttlKeys []string
	found := map[string]bool{}
	ttl := in.ttl
	for _, h := range have {
		k := key(in.set.Type, spec{h.Value, h.Priority, h.Weight, h.Port})
		if ttl == 0 {
			ttl = h.TTL // new records take the set's own time to live
		}
		v, ok := want[k]
		switch {
		case !ok:
			stale.drop(h)
		case in.agingSet && h.Aged != in.aging:
			found[k] = true
			again.drop(h)
			add = append(add, v)
		default:
			found[k] = true
			if in.ttl != 0 && h.TTL != in.ttl {
				ttlKeys = append(ttlKeys, h.Key)
			}
		}
	}
	if ttl == 0 {
		ttl = 3600
	}
	for _, v := range in.values {
		if k := key(in.set.Type, v); !found[k] {
			found[k] = true
			add = append(add, v)
		}
	}
	// A record added again goes first, as the server refuses a second record with the same data. Other new
	// values go in before the stale ones leave, so a failed add keeps them; but a name holds one CNAME, so an
	// old alias leaves first.
	if in.set.Type == "CNAME" {
		again.keys, again.recs = append(again.keys, stale.keys...), append(again.recs, stale.recs...)
		stale = drops{}
	}
	if err := again.step(r, s, in.set, where); err != nil {
		return err
	}
	if len(add) > 0 {
		if err := ready.Change(r, fmt.Sprintf("add to %s, ttl %d: %s", where, ttl, shows(in.set.Type, add)), s.Ready, func() error {
			return s.Add(in.set, add, addOptions{ttl, in.aging, in.anyCanUpdate})
		}); err != nil {
			return err
		}
	}
	if err := stale.step(r, s, in.set, where); err != nil {
		return err
	}
	if len(ttlKeys) > 0 {
		return ready.Change(r, fmt.Sprintf("set the time to live of %d records of %s to %d", len(ttlKeys), where, in.ttl), s.Ready, func() error {
			return s.SetTTL(in.set, ttlKeys, in.ttl)
		})
	}
	return nil
}

// drops are records to remove, by their keys, with their values for the log.
type drops struct {
	keys []string
	recs []spec
}

func (d *drops) drop(h record) {
	d.keys = append(d.keys, h.Key)
	d.recs = append(d.recs, spec{h.Value, h.Priority, h.Weight, h.Port})
}

func (d drops) step(r *task.Run, s server, set rrset, where string) error {
	if len(d.keys) == 0 {
		return nil
	}
	return ready.Change(r, fmt.Sprintf("remove from %s: %s", where, shows(set.Type, d.recs)), s.Ready, func() error { return s.Remove(set, d.keys) })
}

// readInputs reads and checks every input, before anything is read from the server.
func readInputs() (inputs, error) {
	var in inputs
	zone, err := task.Required("zone")
	if err != nil {
		return in, err
	}
	if in.set.Zone, err = dnsName("zone", zone, false); err != nil {
		return in, err
	}
	name, err := task.Required("name")
	if err != nil {
		return in, err
	}
	if in.set.Name, err = relName(name, in.set.Zone); err != nil {
		return in, err
	}
	if task.Input("type") == "" {
		return in, fmt.Errorf("the input type is required")
	}
	if in.set.Type, err = task.Choice("type", "A", "AAAA", "CNAME", "DHCID", "MX", "NS", "PTR", "SRV", "TXT"); err != nil {
		return in, err
	}
	typ := in.set.Type
	if in.state, err = task.Choice("state", "present", "absent"); err != nil {
		return in, err
	}
	in.state = cmp.Or(in.state, "present")
	if in.ttl, err = intIn("ttl", 1, 31557600); err != nil {
		return in, err
	}
	if in.aging, in.agingSet, err = task.Bool("aging"); err != nil {
		return in, err
	}
	if in.anyCanUpdate, _, err = task.Bool("allowUpdateAny"); err != nil {
		return in, err
	}
	nums := map[string]*int{"priority": &in.priority, "weight": &in.weight, "port": &in.prt}
	for _, n := range []string{"priority", "weight", "port"} {
		v, err := intIn(n, 0, 65535)
		if err != nil {
			return in, err
		}
		*nums[n] = v
		given := task.Input(n) != ""
		switch {
		case given && typ != "SRV" && !(n == "priority" && typ == "MX"):
			if n == "priority" {
				return in, fmt.Errorf("the input priority is for MX and SRV records, not %s", typ)
			}
			return in, fmt.Errorf("the input %s is for SRV records, not %s", n, typ)
		case !given && (typ == "SRV" || n == "priority" && typ == "MX") && task.Input("value") != "":
			return in, fmt.Errorf("the input %s is needed for %s records", n, typ)
		}
	}
	if scope := task.Input("zoneScope"); scope != "" {
		if !scopeName.MatchString(scope) {
			return in, fmt.Errorf("the input zoneScope is %q; give a scope name of letters, digits, -, _ and ., not starting with -", scope)
		}
		in.set.Scope = scope
	}
	if err := localComputer("computerName"); err != nil {
		return in, err
	}
	for _, line := range strings.Split(task.Input("value"), "\n") {
		v := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if v == "" {
			continue
		}
		if err := checkValue(typ, v); err != nil {
			return in, err
		}
		in.values = append(in.values, spec{v, in.priority, in.weight, in.prt})
	}
	switch {
	case in.state == "present" && len(in.values) == 0:
		return in, fmt.Errorf("the input value is required with state present")
	case typ == "CNAME" && len(in.values) > 1:
		return in, fmt.Errorf("the input value holds %d aliases; a CNAME record has one", len(in.values))
	}
	return in, nil
}

// checkValue checks one value of a record of type typ.
func checkValue(typ, v string) error {
	if err := check.Line("value", v); err != nil {
		return err
	}
	ip := net.ParseIP(v)
	switch {
	case typ == "A" && (ip == nil || ip.To4() == nil || strings.Contains(v, ":")):
		return fmt.Errorf("the input value holds %q, which is not an IPv4 address", v)
	case typ == "AAAA" && (ip == nil || !strings.Contains(v, ":")):
		return fmt.Errorf("the input value holds %q, which is not an IPv6 address", v)
	case slices.Contains(hostTypes, typ):
		_, err := dnsName("value", v, false)
		return err
	case typ == "DHCID":
		if _, err := base64.StdEncoding.DecodeString(v); err != nil {
			return fmt.Errorf("the input value holds %q, which is not base64", v)
		}
	}
	return nil
}

// key writes a record one way, so values compare whatever case, final dot or address form they are written in.
func key(typ string, v spec) string {
	val := v.Value
	switch {
	case typ == "A" || typ == "AAAA":
		if ip := net.ParseIP(val); ip != nil {
			val = ip.String()
		}
	case slices.Contains(hostTypes, typ):
		val = strings.ToLower(strings.TrimSuffix(val, "."))
	}
	return strings.Join([]string{val, strconv.Itoa(v.Priority), strconv.Itoa(v.Weight), strconv.Itoa(v.Port)}, "|")
}

func show(typ string, v spec) string {
	switch typ {
	case "MX":
		return fmt.Sprintf("%s (preference %d)", v.Value, v.Priority)
	case "SRV":
		return fmt.Sprintf("%s:%d (priority %d, weight %d)", v.Value, v.Port, v.Priority, v.Weight)
	}
	return v.Value
}

func shows(typ string, vs []spec) string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = show(typ, v)
	}
	return strings.Join(out, ", ")
}

// relName turns the name input into a name relative to zone, @ for the zone itself.
func relName(v, zone string) (string, error) {
	n := strings.TrimSuffix(v, ".")
	switch {
	case n == "@" || strings.EqualFold(n, zone):
		return "@", nil
	case len(n) > len(zone)+1 && strings.EqualFold(n[len(n)-len(zone)-1:], "."+zone):
		n = n[:len(n)-len(zone)-1]
	}
	if _, err := dnsName("name", n, true); err != nil {
		return "", err
	}
	return n, nil
}

func intIn(name string, lo, hi int) (int, error) {
	v, err := task.Int(name, 0)
	if err != nil {
		return 0, err
	}
	if task.Input(name) != "" && (v < lo || v > hi) {
		return 0, fmt.Errorf("the input %s is %d; give a number from %d to %d", name, v, lo, hi)
	}
	return v, nil
}

var (
	label     = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_-]{0,62})$`)
	scopeName = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.-]{0,127}$`)
)

// dnsName checks a DNS name of labels made of letters, digits, - and _, none starting with -, and returns it
// without a final dot. With wildcard, the first label may be *.
func dnsName(input, v string, wildcard bool) (string, error) {
	n := strings.TrimSuffix(v, ".")
	bad := len(n) == 0 || len(n) > 253
	for i, l := range strings.Split(n, ".") {
		bad = bad || !label.MatchString(l) && !(wildcard && i == 0 && l == "*")
	}
	if bad {
		return "", fmt.Errorf("the input %s is %q, which is not a DNS name: labels of letters, digits, - and _ separated by dots, none starting with -", input, v)
	}
	return n, nil
}

// hostname is os.Hostname; tests replace it.
var hostname = os.Hostname

// localComputer accepts only this machine in input: empty, ., localhost, or the machine's own name, also
// with a domain after it.
func localComputer(input string) error {
	v := task.Input(input)
	if v == "" || v == "." || strings.EqualFold(v, "localhost") {
		return nil
	}
	if err := check.Line(input, v); err != nil {
		return err
	}
	if h, err := hostname(); err == nil && h != "" {
		first, _, _ := strings.Cut(v, ".")
		short, _, _ := strings.Cut(h, ".")
		if strings.EqualFold(first, short) {
			return nil
		}
	}
	return fmt.Errorf("the input %s is %q; this task acts on the DNS Server of the agent's own machine only. Leave it empty, or run the step on an agent on %s", input, v, v)
}
