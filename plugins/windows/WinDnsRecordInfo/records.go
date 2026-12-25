// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
)

// query is what recordScript gets as its parameters; empty fields are left out of the cmdlet call.
type query struct {
	Zone      string `json:"zone"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	ZoneScope string `json:"zoneScope"`
}

// record is one resource record: recordScript fills the first five fields, run adds the last two.
type record struct {
	Name         string         `json:"name"`
	Type         string         `json:"type"`
	TTL          int64          `json:"ttl"`
	Timestamp    *string        `json:"timestamp"`
	Data         map[string]any `json:"data"`
	Aging        bool           `json:"aging"`
	RecordValues []string       `json:"recordValues"`
}

// machine is every read WinDnsRecordInfo makes.
type machine interface {
	HasRole() (bool, error)                                  // whether the DNS Server service is installed
	Records(q query) (zoneFound bool, r []record, err error) // a name that has no records gives none, not an error
}

var inputNames = []string{"zone", "name", "type", "zoneScope"}

var types = []string{"A", "AAAA", "CNAME", "DHCID", "DNAME", "DNSKEY", "DS", "HINFO", "MX", "NAPTR", "NS", "NSEC", "NSEC3",
	"NSEC3PARAM", "PTR", "RP", "RRSIG", "SOA", "SRV", "TLSA", "TXT", "WINS", "WINSR"}

// valueKeys names, for the types that have one, the data field that is the record's main value.
var valueKeys = map[string]string{"A": "IPv4Address", "AAAA": "IPv6Address", "CNAME": "HostNameAlias", "DHCID": "DHCID",
	"MX": "MailExchange", "NS": "NameServer", "PTR": "PtrDomainName", "SRV": "DomainName", "TXT": "DescriptiveText"}

var (
	label     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,62}$`)
	scopeName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,254}$`)
)

// dnsName checks v, the value of input, is a DNS name; wildcard allows * as its first label.
func dnsName(input, v string, wildcard bool) error {
	s := strings.TrimSuffix(v, ".")
	ok := s != "" && len(s) <= 253
	for i, l := range strings.Split(s, ".") {
		ok = ok && (label.MatchString(l) || wildcard && i == 0 && l == "*")
	}
	if !ok {
		return fmt.Errorf("the input %s is %q; give a DNS name of letters, digits, - and _ in labels of at most 63 characters joined by dots, not starting with -", input, v)
	}
	return nil
}

// relative turns name into the form the DNS server takes: relative to zone, @ for the zone itself.
func relative(name, zone string) string {
	n := strings.TrimSuffix(name, ".")
	if strings.EqualFold(n, zone) {
		return "@"
	}
	if cut := len(n) - len(zone) - 1; cut > 0 && strings.EqualFold(n[cut:], "."+zone) {
		return n[:cut]
	}
	return n
}

// readInputs checks every input before anything is read.
func readInputs() (query, error) {
	var q query
	zone, err := task.Required("zone")
	if err != nil {
		return q, err
	}
	if err := dnsName("zone", zone, false); err != nil {
		return q, err
	}
	q.Zone = strings.TrimSuffix(zone, ".")
	if name := task.Input("name"); name != "" {
		if name != "@" {
			if err := dnsName("name", name, true); err != nil {
				return q, err
			}
		}
		q.Name = relative(name, q.Zone)
	}
	if q.Type, err = task.Choice("type", types...); err != nil {
		return q, err
	}
	if q.ZoneScope = task.Input("zoneScope"); q.ZoneScope != "" && !scopeName.MatchString(q.ZoneScope) {
		return q, fmt.Errorf("the input zoneScope is %q; give a scope name of letters, digits, ., - and _, not starting with - or .", q.ZoneScope)
	}
	return q, nil
}

// values gives the main values of r, from the data field its type names.
func values(r record) []string {
	out := []string{}
	switch v := r.Data[valueKeys[strings.ToUpper(r.Type)]].(type) {
	case nil:
	case string:
		out = append(out, v)
	case []any:
		for _, s := range v {
			out = append(out, fmt.Sprint(s))
		}
	default:
		out = append(out, fmt.Sprint(v))
	}
	return out
}

func run(m machine) error {
	q, err := readInputs()
	if err != nil {
		return err
	}
	role, err := m.HasRole()
	if err != nil {
		return fmt.Errorf("check for the DNS Server role: %w", err)
	}
	if !role {
		return errors.New("WinDnsRecordInfo needs the DNS Server role on the agent's machine; it reads the zones of the local DNS server only")
	}
	found, recs, err := m.Records(q)
	if err != nil {
		return fmt.Errorf("read the records of zone %s: %w", q.Zone, err)
	}
	if !found {
		return fmt.Errorf("the input zone is %q, but the DNS server on this machine has no such zone", q.Zone)
	}
	if recs == nil {
		recs = []record{}
	}
	for i := range recs {
		recs[i].Aging = recs[i].Timestamp != nil
		recs[i].RecordValues = values(recs[i])
	}
	slices.SortStableFunc(recs, func(a, b record) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Type, b.Type),
			slices.Compare(a.RecordValues, b.RecordValues))
	})
	n := len(recs)
	task.Log("Zone %s has %d matching records", q.Zone, n)
	return infoout.Write("WinDnsRecordInfo", map[string]any{"records": recs},
		map[string]string{"exists": strconv.FormatBool(n > 0), "count": strconv.Itoa(n)})
}
