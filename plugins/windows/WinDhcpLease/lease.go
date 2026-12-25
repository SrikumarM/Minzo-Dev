// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"fmt"
	"net"
	"os"
	"regexp"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/ready"
)

// entry is one address of the DHCP Server that matched the ip or mac input: a reservation (with its lease's
// state, InactiveReservation when the client holds none) or a lease.
type entry struct {
	IP          string `json:"ip"`
	ScopeID     string `json:"scopeId"`
	ClientID    string `json:"clientId"`
	Reserved    bool   `json:"reserved"`
	Name        string `json:"name"`
	Description string `json:"description"`
	HostName    string `json:"hostName"`
	State       string `json:"state"`
}

// server is the DHCP Server of this machine. Apply runs one DhcpServer cmdlet, named by a constant of this
// file, with args named as its parameters.
type server interface {
	Role() error
	// Ready fails when the agent cannot make a change; it is checked before a change, so a refused step reports none.
	Ready() error
	Find(ip, mac string) ([]entry, error)
	Apply(cmdlet string, args map[string]any) error
}

type inputs struct {
	ip, mac, scope, typ, state, name, desc, host, reg string
	days                                              int
}

// now is time.Now; tests replace it.
var now = time.Now

// dnsRR maps dnsRegtype to the -DnsRR value of Add-DhcpServerv4Lease.
var dnsRR = map[string]string{"aptr": "AandPTR", "a": "A", "noreg": "NoRegistration"}

func run(r *task.Run, s server) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	if err := s.Role(); err != nil {
		return err
	}
	found, err := s.Find(in.ip, in.mac)
	if err != nil {
		return err
	}
	var targets, conflicts []entry
	for _, e := range found {
		e.IP, e.ClientID = ipv4(e.IP), cmp.Or(mac(e.ClientID), strings.ToLower(e.ClientID))
		kind := "lease"
		if e.Reserved {
			kind = "reservation"
		}
		task.Log("Found the %s %s for %s in the scope %s (%s), name %q", kind, e.IP, e.ClientID, e.ScopeID, e.State, cmp.Or(e.Name, e.HostName))
		ipEq, macEq := in.ip != "" && e.IP == in.ip, in.mac != "" && e.ClientID == in.mac
		switch {
		case (in.ip == "" || ipEq) && (in.mac == "" || macEq):
			targets = append(targets, e)
		case in.ip != "" && in.mac != "" && (ipEq || e.Reserved && macEq):
			conflicts = append(conflicts, e)
		}
	}
	if in.state == "absent" {
		for _, t := range targets {
			if err := remove(r, s, t); err != nil {
				return err
			}
		}
		return nil
	}
	if len(conflicts) > 0 {
		c := conflicts[0]
		if c.IP == in.ip {
			return fmt.Errorf("the IP %s belongs to the client %s, not %s; remove that first with state absent", c.IP, c.ClientID, in.mac)
		}
		return fmt.Errorf("the client %s has the reservation %s in the scope %s, not %s; remove that first with state absent", c.ClientID, c.IP, c.ScopeID, in.ip)
	}
	if len(targets) > 1 {
		var ips []string
		for _, t := range targets {
			ips = append(ips, t.IP)
		}
		return fmt.Errorf("the client %s holds %d addresses (%s); give the input ip to pick one", in.mac, len(targets), strings.Join(ips, ", "))
	}
	if len(targets) == 0 {
		return create(r, s, in)
	}
	t := targets[0]
	if in.scope != "" && t.ScopeID != in.scope {
		return fmt.Errorf("the %s %s is in the scope %s, not the input scopeId %s", in.typ, t.IP, t.ScopeID, in.scope)
	}
	outputs(t.IP, t.ClientID, t.ScopeID)
	if in.typ == "reservation" {
		if !t.Reserved {
			args := map[string]any{"ScopeId": t.ScopeID, "IPAddress": t.IP, "ClientId": t.ClientID}
			optional(args, "Name", cmp.Or(in.name, t.HostName))
			optional(args, "Description", cmp.Or(in.desc, t.Description))
			return ready.Change(r, fmt.Sprintf("turn the lease %s of %s into a reservation", t.IP, t.ClientID), s.Ready, func() error {
				return s.Apply("Add-DhcpServerv4Reservation", args)
			})
		}
		args := map[string]any{"IPAddress": t.IP}
		var what []string
		if in.name != "" && in.name != t.Name {
			args["Name"] = in.name
			what = append(what, fmt.Sprintf("name %q", in.name))
		}
		if in.desc != "" && in.desc != t.Description {
			args["Description"] = in.desc
			what = append(what, fmt.Sprintf("description %q", in.desc))
		}
		if len(what) == 0 {
			return nil
		}
		return ready.Change(r, fmt.Sprintf("set the %s of the reservation %s", strings.Join(what, " and "), t.IP), s.Ready, func() error {
			return s.Apply("Set-DhcpServerv4Reservation", args)
		})
	}
	if !t.Reserved {
		if in.days != 0 || in.host != "" || in.reg != "" || in.desc != "" {
			task.Log("The lease %s exists; duration, dnsHostname, dnsRegtype and description apply to new leases only", t.IP)
		}
		return nil
	}
	if err := ready.Change(r, fmt.Sprintf("remove the reservation %s of %s, leaving a lease", t.IP, t.ClientID), s.Ready, func() error {
		return s.Apply("Remove-DhcpServerv4Reservation", map[string]any{"IPAddress": t.IP})
	}); err != nil {
		return err
	}
	// The script adds the lease only when the server holds none for the address, as when the client had not taken it.
	args := leaseArgs(in, t.ScopeID, t.IP, t.ClientID, cmp.Or(in.host, t.HostName), cmp.Or(in.desc, t.Description))
	return ready.Change(r, fmt.Sprintf("keep a lease %s for %s", t.IP, t.ClientID), s.Ready, func() error { return s.Apply("Add-DhcpServerv4Lease", args) })
}

// create adds the reservation or lease when the server has none for the inputs.
func create(r *task.Run, s server, in inputs) error {
	switch {
	case in.ip == "" || in.mac == "":
		return fmt.Errorf("no %s found for %s; the inputs ip and mac are both needed to create one", in.typ, cmp.Or(in.ip, in.mac))
	case in.scope == "":
		return fmt.Errorf("no %s found for %s and %s; the input scopeId is needed to create one", in.typ, in.ip, in.mac)
	}
	outputs(in.ip, in.mac, in.scope)
	if in.typ == "reservation" {
		args := map[string]any{"ScopeId": in.scope, "IPAddress": in.ip, "ClientId": in.mac}
		optional(args, "Name", in.name)
		optional(args, "Description", in.desc)
		return ready.Change(r, fmt.Sprintf("reserve %s for %s in the scope %s", in.ip, in.mac, in.scope), s.Ready, func() error {
			return s.Apply("Add-DhcpServerv4Reservation", args)
		})
	}
	args := leaseArgs(in, in.scope, in.ip, in.mac, in.host, in.desc)
	return ready.Change(r, fmt.Sprintf("add a lease %s for %s in the scope %s", in.ip, in.mac, in.scope), s.Ready, func() error {
		return s.Apply("Add-DhcpServerv4Lease", args)
	})
}

// remove removes a reservation and the lease of its address.
func remove(r *task.Run, s server, t entry) error {
	addr := map[string]any{"ScopeId": t.ScopeID, "IPAddress": t.IP}
	if t.Reserved {
		if err := ready.Change(r, fmt.Sprintf("remove the reservation %s of %s", t.IP, t.ClientID), s.Ready, func() error {
			return s.Apply("Remove-DhcpServerv4Reservation", map[string]any{"IPAddress": t.IP})
		}); err != nil {
			return err
		}
		if t.State == "InactiveReservation" {
			return nil
		}
	}
	// The script skips a lease that went with the reservation.
	return ready.Change(r, fmt.Sprintf("remove the lease %s of %s", t.IP, t.ClientID), s.Ready, func() error { return s.Apply("Remove-DhcpServerv4Lease", addr) })
}

func leaseArgs(in inputs, scope, ip, client, host, desc string) map[string]any {
	args := map[string]any{"ScopeId": scope, "IPAddress": ip, "ClientId": client}
	optional(args, "HostName", host)
	optional(args, "Description", desc)
	if in.days > 0 {
		args["LeaseExpiryTime"] = now().Add(time.Duration(in.days) * 24 * time.Hour).Format("2006-01-02T15:04:05")
	}
	optional(args, "DnsRR", dnsRR[in.reg])
	return args
}

func optional(args map[string]any, k, v string) {
	if v != "" {
		args[k] = v
	}
}

func outputs(ip, client, scope string) {
	task.SetOutput("ipAddress", ip)
	task.SetOutput("mac", client)
	task.SetOutput("scopeId", scope)
}

// readInputs reads and checks every input, before anything is read from the server.
func readInputs() (inputs, error) {
	var in inputs
	var err error
	for _, a := range []struct {
		input string
		to    *string
	}{{"ip", &in.ip}, {"scopeId", &in.scope}} {
		if v := task.Input(a.input); v != "" {
			if *a.to = ipv4(v); *a.to == "" {
				return in, fmt.Errorf("the input %s is %q, which is not an IPv4 address such as 192.168.1.50", a.input, v)
			}
		}
	}
	if v := task.Input("mac"); v != "" {
		if in.mac = mac(v); in.mac == "" {
			return in, fmt.Errorf("the input mac is %q, which is not a MAC address such as 00-15-5D-01-02-03", v)
		}
	}
	if in.ip == "" && in.mac == "" {
		return in, fmt.Errorf("the input ip or mac is required")
	}
	if in.typ, err = choice("type", "reservation", "reservation", "lease"); err != nil {
		return in, err
	}
	if in.state, err = choice("state", "present", "present", "absent"); err != nil {
		return in, err
	}
	if in.reg, err = task.Choice("dnsRegtype", "aptr", "a", "noreg"); err != nil {
		return in, err
	}
	if in.days, err = task.Int("duration", 0); err != nil {
		return in, err
	}
	if task.Input("duration") != "" && (in.days < 1 || in.days > 3650) {
		return in, fmt.Errorf("the input duration is %d; give days from 1 to 3650", in.days)
	}
	in.name, in.desc = task.Input("reservationName"), task.Input("description")
	for k, v := range map[string]string{"reservationName": in.name, "description": in.desc} {
		if err := check.Line(k, v); err != nil {
			return in, err
		}
	}
	if in.host = task.Input("dnsHostname"); in.host != "" && !hostName.MatchString(in.host) {
		return in, fmt.Errorf("the input dnsHostname is %q, which is not a host name such as pc1.corp.example.com", in.host)
	}
	if err := localComputer("computerName"); err != nil {
		return in, err
	}
	if in.typ == "reservation" {
		for k, set := range map[string]bool{"duration": in.days != 0, "dnsHostname": in.host != "", "dnsRegtype": in.reg != ""} {
			if set {
				return in, fmt.Errorf("the input %s is for type lease; a reservation does not end and takes no DNS settings", k)
			}
		}
	} else if in.name != "" {
		return in, fmt.Errorf("the input reservationName is for type reservation, not lease")
	}
	return in, nil
}

var (
	hostName = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_-]{0,62})(\.[A-Za-z0-9_]([A-Za-z0-9_-]{0,62}))*\.?$`)
	macRe    = regexp.MustCompile(`^[0-9A-Fa-f]{2}([-:.]?[0-9A-Fa-f]{2}){5}$`)
)

// ipv4 writes an IPv4 address one way, or returns "" when v is not one.
func ipv4(v string) string {
	ip := net.ParseIP(strings.TrimSpace(v))
	if ip == nil || ip.To4() == nil || strings.Contains(v, ":") {
		return ""
	}
	return ip.To4().String()
}

// mac writes a MAC address as the DHCP Server does, such as 00-15-5d-01-02-03, or returns "" when v is not one.
func mac(v string) string {
	v = strings.TrimSpace(v)
	if !macRe.MatchString(v) {
		return ""
	}
	h := strings.ToLower(strings.NewReplacer("-", "", ":", "", ".", "").Replace(v))
	return strings.Join([]string{h[0:2], h[2:4], h[4:6], h[6:8], h[8:10], h[10:12]}, "-")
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
	return fmt.Errorf("the input %s is %q; this task acts on the DHCP Server of the agent's own machine only. Leave it empty, or run the step on an agent on %s", input, v, v)
}

// choice is task.Choice with a default for an empty input.
func choice(name, def string, options ...string) (string, error) {
	v, err := task.Choice(name, options...)
	if v == "" && err == nil {
		v = def
	}
	return v, err
}
