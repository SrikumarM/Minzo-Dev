// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
)

// validHost is a host name; an IP address is checked with net.ParseIP.
var validHost = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,252}$`)

// tcpStates are the names of the TCP states in /proc/net/tcp, by their hex code.
var tcpStates = map[string]string{"01": "ESTABLISHED", "02": "SYN_SENT", "03": "SYN_RECV", "04": "FIN_WAIT1",
	"05": "FIN_WAIT2", "06": "TIME_WAIT", "07": "CLOSE", "08": "CLOSE_WAIT", "09": "LAST_ACK", "0A": "LISTEN", "0B": "CLOSING"}

// defaultActive are the states that count as an active connection when activeConnectionStates is empty.
var defaultActive = []string{"ESTABLISHED", "FIN_WAIT1", "FIN_WAIT2", "SYN_RECV", "SYN_SENT", "TIME_WAIT"}

// procNet holds the tcp and tcp6 tables; tests point it at a folder of their own.
var procNet = "/proc/net"

// unit is one second of the timeout, delay and sleep inputs; tests make it shorter.
var unit = time.Second

func run(checkOnly bool) error {
	host := task.Input("host")
	if host == "" {
		host = "127.0.0.1"
	}
	if net.ParseIP(host) == nil && !validHost.MatchString(host) {
		return fmt.Errorf("the input host %q is not a host name or an IP address", host)
	}
	port, err := task.Int("port", 0)
	if err != nil {
		return err
	}
	path, search := task.Input("path"), task.Input("search")
	portState, err := task.Choice("portState", "started", "stopped", "drained")
	if err != nil {
		return err
	}
	pathState, err := task.Choice("pathState", "present", "absent")
	if err != nil {
		return err
	}
	secs := map[string]int{}
	for _, in := range []struct {
		name     string
		def, min int
	}{{"timeout", 300, 0}, {"delay", 0, 0}, {"sleep", 1, 1}, {"connectTimeout", 5, 1}} {
		if secs[in.name], err = task.Int(in.name, in.def); err != nil {
			return err
		}
		if secs[in.name] < in.min {
			return fmt.Errorf("the input %s is %d, not %d or more", in.name, secs[in.name], in.min)
		}
		// More would overflow the time.Duration the wait is counted in.
		if secs[in.name] > math.MaxInt32 {
			return fmt.Errorf("the input %s is %d, more than %d", in.name, secs[in.name], math.MaxInt32)
		}
	}

	msg := task.Input("msg")
	exclude, states := task.List("excludeHosts"), task.List("activeConnectionStates")
	for _, h := range exclude {
		if net.ParseIP(h) == nil && !validHost.MatchString(h) {
			return fmt.Errorf("the input excludeHosts holds %q, not a host name or an IP address", h)
		}
	}
	for i, st := range states {
		states[i] = strings.ToUpper(st)
		if !slices.Contains(slices.Collect(maps.Values(tcpStates)), states[i]) {
			return fmt.Errorf("the input activeConnectionStates holds %q, not a TCP state such as ESTABLISHED or TIME_WAIT", st)
		}
	}
	if len(states) == 0 {
		states = defaultActive
	}
	if (len(exclude) > 0 || task.Input("activeConnectionStates") != "") && portState != "drained" {
		return errors.New("the inputs excludeHosts and activeConnectionStates need port state drained")
	}

	var what string
	var holds func(deadline time.Time) bool
	switch {
	case (task.Input("port") != "") == (path != ""):
		return errors.New("give either the input port or the input path")
	case path == "" && (port < 1 || port > 65535):
		return fmt.Errorf("the input port is %d, not between 1 and 65535", port)
	case path == "" && search != "":
		return errors.New("the input search needs the input path")
	case path == "" && portState == "drained":
		local, err := resolve(host)
		if err != nil {
			return fmt.Errorf("the input host: %w", err)
		}
		var skip []net.IP
		for _, h := range exclude {
			ips, err := resolve(h)
			if err != nil {
				return fmt.Errorf("the input excludeHosts: %w", err)
			}
			skip = append(skip, ips...)
		}
		what = fmt.Sprintf("port %d on %s to have no active connections", port, host)
		holds = func(time.Time) bool {
			n, err := activeConnections(local, skip, port, states)
			if err != nil {
				task.Warning(err.Error())
			}
			return err == nil && n == 0
		}
	case path == "":
		addr := net.JoinHostPort(host, strconv.Itoa(port))
		open := portState != "stopped"
		what = map[bool]string{true: addr + " to accept connections", false: addr + " to refuse connections"}[open]
		holds = func(deadline time.Time) bool {
			// Each try waits at most connectTimeout, so a closed port that drops packets is not waited on forever.
			c, err := net.DialTimeout("tcp", addr, min(max(time.Until(deadline), 100*time.Millisecond), time.Duration(secs["connectTimeout"])*unit))
			if err == nil {
				c.Close()
			}
			return (err == nil) == open
		}
	case search != "":
		if pathState == "absent" {
			return errors.New("the input search needs path state present")
		}
		// (?m): ^ and $ match at each line, as a log is searched line by line
		re, err := regexp.Compile("(?m)" + search)
		if err != nil {
			return fmt.Errorf("the input search is not a valid regular expression: %w", err)
		}
		what = fmt.Sprintf("%s to contain a match for %q", path, search)
		holds = func(time.Time) bool {
			data, err := os.ReadFile(path)
			return err == nil && re.Match(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")))
		}
	default:
		exists := pathState != "absent"
		what = map[bool]string{true: path + " to exist", false: path + " to be removed"}[exists]
		holds = func(time.Time) bool {
			_, err := os.Stat(path)
			return (err == nil) == exists
		}
	}

	if path != "" && (!filepath.IsAbs(path) || slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "..")) {
		return fmt.Errorf("the input path %q must be an absolute path without .. parts", path)
	}
	if checkOnly {
		// Check once and never fail: in a dry run the step that would make it hold has changed nothing.
		now := map[bool]string{true: "it holds now", false: "it does not hold now"}[holds(time.Now().Add(time.Second))]
		task.Log("Would wait up to %ds for %s (checkOnly); %s", secs["timeout"], what, now)
		return nil
	}
	task.Log("Waiting up to %ds for %s", secs["timeout"], what)
	time.Sleep(time.Duration(secs["delay"]) * unit)
	start := time.Now()
	deadline := start.Add(time.Duration(secs["timeout"]) * unit)
	for {
		if holds(deadline) {
			task.Log("Done after %s: %s", time.Since(start).Round(time.Millisecond), what)
			return nil
		}
		left := time.Until(deadline)
		if left <= 0 {
			if msg != "" {
				task.Log("Timed out after %ds waiting for %s", secs["timeout"], what)
				return errors.New(msg)
			}
			return fmt.Errorf("timed out after %ds waiting for %s", secs["timeout"], what)
		}
		time.Sleep(min(time.Duration(secs["sleep"])*unit, left))
	}
}

// activeConnections counts the TCP connections on the local port in one of states whose local address is in
// local (any address, when local holds 0.0.0.0 or ::) and whose remote address is not in skip.
func activeConnections(local, skip []net.IP, port int, states []string) (int, error) {
	n := 0
	for _, f := range []string{"tcp", "tcp6"} {
		data, err := os.ReadFile(filepath.Join(procNet, f))
		if errors.Is(err, os.ErrNotExist) && f == "tcp6" {
			continue // no IPv6 on this machine
		}
		if err != nil {
			return 0, fmt.Errorf("read the TCP table: %w", err)
		}
		for line := range strings.Lines(string(data)) {
			c := strings.Fields(line)
			if len(c) < 4 || c[0] == "sl" {
				continue
			}
			lip, lport, ok1 := hexAddr(c[1])
			rip, _, ok2 := hexAddr(c[2])
			if !ok1 || !ok2 || lport != port || !slices.Contains(states, tcpStates[c[3]]) {
				continue
			}
			if slices.ContainsFunc(skip, rip.Equal) {
				continue
			}
			if slices.ContainsFunc(local, func(ip net.IP) bool { return ip.IsUnspecified() || ip.Equal(lip) }) {
				n++
			}
		}
	}
	return n, nil
}

// resolve is the IP addresses of a host name or IP address.
func resolve(host string) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	ips, err := net.LookupIP(host)
	if err != nil {
		return nil, fmt.Errorf("look up %s: %w", host, err)
	}
	return ips, nil
}

// hexAddr reads an address of /proc/net/tcp or tcp6: the IP as 32-bit words in this machine's byte order
// (little-endian on x64), a colon, and the port in hex.
func hexAddr(s string) (net.IP, int, bool) {
	h, p, ok := strings.Cut(s, ":")
	raw, err1 := hex.DecodeString(h)
	port, err2 := strconv.ParseUint(p, 16, 16)
	if !ok || err1 != nil || err2 != nil || (len(raw) != 4 && len(raw) != 16) {
		return nil, 0, false
	}
	// shortcut: assumes a little-endian machine (x64, arm64); a build for a big-endian one must drop this swap.
	for i := 0; i < len(raw); i += 4 {
		raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
	}
	return net.IP(raw), int(port), true
}
