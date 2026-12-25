// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// runner runs a program and returns its stdout and exit code. err is set when the program did not run
// or exited non-zero, so a query that answers through its exit code reads code first. Tests pass a fake.
type runner func(name string, args ...string) (out string, code int, err error)

// sys is the machine the task works on; tests pass a temp root and fakes.
type sys struct {
	root string // "/" on the machine; /etc/services is read under it
	has  func(name string) bool
	run  runner
}

var safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func run(r *task.Run, s sys) error {
	state, err := task.Choice("state", "open", "closed")
	if err != nil {
		return err
	}
	if state == "" {
		return errors.New("the input state is required")
	}
	open := state == "open"
	port, service := task.Input("port"), task.Input("service")
	if (port == "") == (service == "") {
		return errors.New("set either the input port or the input service, not both")
	}
	proto, err := task.Choice("protocol", "tcp", "udp")
	if err != nil {
		return err
	}
	if proto == "" {
		proto = "tcp"
	}
	var lo, hi int
	if port != "" {
		if lo, hi, err = parsePort(port); err != nil {
			return err
		}
	}
	if service != "" && !safeName.MatchString(service) {
		return fmt.Errorf("the service %q is not valid", service)
	}
	zone := task.Input("zone")
	if zone != "" && !safeName.MatchString(zone) {
		return fmt.Errorf("the zone %q is not valid", zone)
	}
	backend, err := task.Choice("backend", "auto", "firewalld", "ufw")
	if err != nil {
		return err
	}
	if backend, err = pick(s, backend); err != nil {
		return err
	}
	task.Log("Firewall: %s", backend)

	if backend == "firewalld" {
		kind, value := "service", service
		if port != "" {
			kind, value = "port", strconv.Itoa(lo)+"/"+proto
			if hi != lo {
				value = fmt.Sprintf("%d-%d/%s", lo, hi, proto)
			}
		}
		return firewalld(r, s, open, kind, value, zone)
	}
	if zone != "" {
		task.Warning("ufw has no zones: the input zone is ignored")
	}
	rule, forms := service, []string{service}
	if port != "" {
		rule = strconv.Itoa(lo) + "/" + proto
		if hi != lo {
			rule = fmt.Sprintf("%d:%d/%s", lo, hi, proto)
		}
		forms = []string{rule}
		if hi == lo {
			// ufw allow 8080, with no protocol, opens tcp and udp and is listed so.
			forms = append(forms, strconv.Itoa(lo))
		}
	} else {
		b, _ := os.ReadFile(filepath.Join(s.root, "etc", "services"))
		if f := ufwForm(string(b), service); f != "" {
			forms = append(forms, f)
		}
	}
	return ufw(r, s, open, rule, forms)
}

// parsePort reads 8080 or a range such as 8000-8100 (or 8000:8100).
func parsePort(p string) (lo, hi int, err error) {
	a, b, isRange := strings.Cut(strings.ReplaceAll(p, ":", "-"), "-")
	lo, err1 := strconv.Atoi(a)
	hi, err2 := lo, error(nil)
	if isRange {
		hi, err2 = strconv.Atoi(b)
	}
	if err1 != nil || err2 != nil || strings.Contains(p, "+") || lo < 1 || hi > 65535 || lo > hi {
		return 0, 0, fmt.Errorf("the port %q is not a port from 1 to 65535 or a range such as 8000-8100", p)
	}
	return lo, hi, nil
}

// pick resolves the backend input: auto takes a running firewalld, else ufw.
func pick(s sys, backend string) (string, error) {
	switch backend {
	case "firewalld", "ufw":
		tool := map[string]string{"firewalld": "firewall-cmd", "ufw": "ufw"}[backend]
		if !s.has(tool) {
			return "", fmt.Errorf("%s is not on PATH: install %s or choose another backend", tool, backend)
		}
		return backend, nil
	}
	if s.has("firewall-cmd") {
		if _, code, _ := s.run("firewall-cmd", "--state"); code == 0 {
			return "firewalld", nil
		}
	}
	if s.has("ufw") {
		return "ufw", nil
	}
	if s.has("firewall-cmd") {
		return "", errors.New("firewalld is installed but not running, and ufw is not installed")
	}
	return "", errors.New("no firewall found: LinuxFirewall needs firewall-cmd (firewalld) or ufw on PATH")
}

// firewalld brings the permanent and the runtime configuration to open or closed, each only when it
// differs. No --reload, which would drop other runtime-only rules.
func firewalld(r *task.Run, s sys, open bool, kind, value, zone string) error {
	var z []string
	if zone != "" {
		z = []string{"--zone=" + zone}
	}
	for _, perm := range []bool{true, false} {
		args, where := z, "runtime"
		if perm {
			args, where = slices.Concat([]string{"--permanent"}, z), "permanent"
		}
		_, code, err := s.run("firewall-cmd", slices.Concat(args, []string{"--query-" + kind + "=" + value})...)
		if code != 0 && code != 1 {
			return err
		}
		if (code == 0) == open {
			continue
		}
		verb, what := "--add-", "open"
		if !open {
			verb, what = "--remove-", "close"
		}
		err = r.Change(fmt.Sprintf("%s %s %s in firewalld (%s)", what, kind, value, where), func() error {
			_, _, err := s.run("firewall-cmd", slices.Concat(args, []string{verb + kind + "=" + value})...)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// ufw reads the rules added with ufw allow, which works while ufw is inactive. It adds rule, or deletes
// every listed rule that matches one of forms, each in the form ufw lists it.
func ufw(r *task.Run, s sys, open bool, rule string, forms []string) error {
	out, _, err := s.run("ufw", "show", "added")
	if err != nil {
		return err
	}
	var found []string
	for line := range strings.Lines(out) {
		// ufw allow 8080/tcp, maybe followed by comment '...'; rules with from, to or on are other rules.
		f := strings.Fields(line)
		if len(f) >= 3 && f[0] == "ufw" && f[1] == "allow" && slices.Contains(forms, f[2]) && (len(f) == 3 || f[3] == "comment") && !slices.Contains(found, f[2]) {
			found = append(found, f[2])
		}
	}
	if (len(found) > 0) == open {
		return nil
	}
	if open {
		return r.Change("allow "+rule+" in ufw", func() error { _, _, err := s.run("ufw", "allow", rule); return err })
	}
	port, proto, _ := strings.Cut(rule, "/")
	for _, f := range found {
		what, keep := "delete the ufw rule allow "+f, ""
		if !strings.Contains(f, "/") && proto != "" {
			// allow 53 opens tcp and udp: closing one of them keeps the other open.
			keep = port + "/" + map[string]string{"tcp": "udp", "udp": "tcp"}[proto]
			what += " and allow " + keep + " again, so only " + rule + " closes"
		}
		if err := r.Change(what, func() error {
			if _, _, err := s.run("ufw", "delete", "allow", f); err != nil || keep == "" {
				return err
			}
			_, _, err := s.run("ufw", "allow", keep)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// ufwForm is how ufw lists a rule for a service of /etc/services: the service's port, with /tcp or
// /udp when only that protocol has the port in the file. Empty when the name is not there.
func ufwForm(services, name string) string {
	type entry struct{ port, proto string }
	var entries []entry
	port := ""
	for line := range strings.Lines(services) {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		p, proto, ok := strings.Cut(f[1], "/")
		if !ok {
			continue
		}
		entries = append(entries, entry{p, proto})
		if port == "" && (f[0] == name || slices.Contains(f[2:], name)) {
			port = p
		}
	}
	if port == "" {
		return ""
	}
	tcp := slices.Contains(entries, entry{port, "tcp"})
	udp := slices.Contains(entries, entry{port, "udp"})
	switch {
	case tcp && udp:
		return port
	case udp:
		return port + "/udp"
	}
	return port + "/tcp"
}
