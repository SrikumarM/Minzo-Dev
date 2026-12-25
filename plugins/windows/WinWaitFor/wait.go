// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// hostName is a DNS name or a NetBIOS name; an IP address is checked with net.ParseIP.
var hostName = regexp.MustCompile(`^[A-Za-z0-9_](?:[A-Za-z0-9_.-]{0,252})$`)

// tcpConns lists the TCP connections whose local port is port; tests replace it.
var tcpConns = listConns

// conn is one TCP connection as the machine's connection table holds it.
type conn struct {
	state  uint32 // a MIB_TCP_STATE value
	remote net.IP
}

// The MIB_TCP_STATE values of a connection that is not active: closed, listening, in TIME_WAIT or being deleted.
var inactive = map[uint32]bool{1: true, 2: true, 11: true, 12: true}

// unit is one second of the timeout, delay and sleep inputs; tests make it shorter.
var unit = time.Second

func run(checkOnly bool) error {
	host := task.Input("host")
	if host == "" {
		host = "127.0.0.1"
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
	}{{"timeout", 300, 0}, {"delay", 0, 0}, {"sleep", 1, 1}, {"connectTimeout", 1, 1}} {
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

	excludes := task.List("excludeHosts")
	for _, h := range excludes {
		if net.ParseIP(h) == nil && !hostName.MatchString(h) {
			return fmt.Errorf("the input excludeHosts holds %q; give host names or IP addresses", h)
		}
	}

	var what string
	var holds func(deadline time.Time) bool
	switch {
	case (task.Input("port") != "") == (path != ""):
		return errors.New("give either the input port or the input path")
	case path == "" && net.ParseIP(host) == nil && !hostName.MatchString(host):
		return fmt.Errorf("the input host is %q; give a host name or an IP address", host)
	case path == "" && (port < 1 || port > 65535):
		return fmt.Errorf("the input port is %d, not between 1 and 65535", port)
	case path == "" && search != "":
		return errors.New("the input search needs the input path")
	case len(excludes) > 0 && (path != "" || portState != "drained"):
		return errors.New("the input excludeHosts needs a port with port state drained")
	case path == "" && portState == "drained":
		skip, err := resolveAll(excludes)
		if err != nil {
			return err
		}
		what = fmt.Sprintf("the connections to local port %d to close", port)
		if len(excludes) > 0 {
			what += " (other than from " + strings.Join(excludes, ", ") + ")"
		}
		holds = func(time.Time) bool {
			conns, err := tcpConns(port)
			if err != nil {
				task.Warning("read the connection table: " + err.Error())
				return false
			}
			return active(conns, skip) == 0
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

	if path != "" {
		if err := check.Path("path", path); err != nil {
			return err
		}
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
			return fmt.Errorf("timed out after %ds waiting for %s", secs["timeout"], what)
		}
		time.Sleep(min(time.Duration(secs["sleep"])*unit, left))
	}
}

// resolveAll turns the excluded hosts into addresses: an IP address as written, a name through DNS.
func resolveAll(hosts []string) ([]net.IP, error) {
	var out []net.IP
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			out = append(out, ip)
			continue
		}
		ips, err := net.LookupIP(h)
		if err != nil {
			return nil, fmt.Errorf("the input excludeHosts: the host %s cannot be resolved: %w", h, err)
		}
		out = append(out, ips...)
	}
	return out, nil
}

// active counts the connections that are open or closing and come from no excluded address.
func active(conns []conn, exclude []net.IP) int {
	n := 0
	for _, c := range conns {
		if inactive[c.state] {
			continue
		}
		skipped := false
		for _, ip := range exclude {
			skipped = skipped || ip.Equal(c.remote)
		}
		if !skipped {
			n++
		}
	}
	return n
}

// parseTable reads a MIB_TCPTABLE (v6 false) or MIB_TCP6TABLE (v6 true) and keeps the rows whose local port is
// port. Ports are stored in network byte order in the low 16 bits of a DWORD; addresses as their bytes in order.
func parseTable(buf []byte, v6 bool, port int) ([]conn, error) {
	if len(buf) < 4 {
		return nil, nil
	}
	// Row size and the offsets of the local port and the remote address. MIB_TCPROW: state, local address, local
	// port, remote address, remote port. MIB_TCP6ROW: state, local address, scope, local port, remote address, scope, port.
	size, localPort, remote, ipLen := 20, 8, 12, 4
	if v6 {
		size, localPort, remote, ipLen = 52, 24, 28, 16
	}
	n := int(binary.LittleEndian.Uint32(buf))
	if n < 0 || n > (len(buf)-4)/size {
		return nil, fmt.Errorf("the connection table says %d rows but holds %d bytes", n, len(buf))
	}
	var out []conn
	for i := range n {
		row := buf[4+i*size : 4+(i+1)*size]
		if p := int(row[localPort])<<8 | int(row[localPort+1]); p != port {
			continue
		}
		out = append(out, conn{state: binary.LittleEndian.Uint32(row), remote: net.IP(bytes.Clone(row[remote : remote+ipLen]))})
	}
	return out, nil
}
