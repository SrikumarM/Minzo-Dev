// SPDX-License-Identifier: Apache-2.0

// Package proxylist checks the proxy and bypass inputs of WinHttpProxy and WinInetProxy, which keep the same
// text forms.
package proxylist

import (
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

var (
	protocols = []string{"http", "https", "ftp", "socks"}
	hostName  = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_.-]{0,251}[A-Za-z0-9_])?$`)
	// bypassItem is a host, an address or a pattern with * in it, with an optional port; never one starting with -.
	bypassItem = regexp.MustCompile(`^[A-Za-z0-9_.*\[\]:][A-Za-z0-9_.*\[\]:-]{0,254}$`)
)

// Proxy checks the proxy input, host:port or protocol=host:port pairs separated by ;, and returns it
// as Windows keeps it: the pairs in the order given, joined by ;, the protocols in lower case.
func Proxy(input, v string) (string, error) {
	bad := func(why string) error { return fmt.Errorf("the input %s is %q; %s", input, v, why) }
	if err := check.Line(input, v); err != nil {
		return "", err
	}
	var parts []string
	for p := range strings.SplitSeq(v, ";") {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return "", bad("give host:port, such as proxy.example.com:8080")
	}
	var out, seen []string
	for _, p := range parts {
		proto, addr, pair := strings.Cut(p, "=")
		if !pair && len(parts) > 1 {
			return "", bad("give one host:port, or protocol=host:port for each part, such as http=proxy1:8080;https=proxy2:8443")
		}
		if !pair {
			addr = p
		} else {
			proto, addr = strings.ToLower(strings.TrimSpace(proto)), strings.TrimSpace(addr)
			if !slices.Contains(protocols, proto) {
				return "", bad(fmt.Sprintf("the protocol %q is not one of %s", proto, strings.Join(protocols, ", ")))
			}
			if slices.Contains(seen, proto) {
				return "", bad(fmt.Sprintf("the protocol %s is given twice", proto))
			}
			seen = append(seen, proto)
		}
		if err := hostPort(addr); err != "" {
			return "", bad(err)
		}
		if pair {
			addr = proto + "=" + addr
		}
		out = append(out, addr)
	}
	return strings.Join(out, ";"), nil
}

// hostPort checks host, host:port or [IPv6]:port and says what is wrong, or returns "".
func hostPort(a string) string {
	if strings.Contains(a, "://") {
		return "give host:port without a scheme such as http://"
	}
	host, port := a, ""
	if strings.HasPrefix(a, "[") || strings.Count(a, ":") == 1 {
		var err error
		if host, port, err = net.SplitHostPort(a); err != nil {
			return "give host:port, such as proxy.example.com:8080"
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 || port[0] == '0' {
			return fmt.Sprintf("the port %q is not 1 to 65535", port)
		}
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Is6() && (port == "" || ip.Zone() != "") {
			return "write an IPv6 address in brackets with a port and no zone, such as [fd00::1]:8080"
		}
		return ""
	}
	if !hostName.MatchString(host) || strings.Contains(host, "..") {
		return fmt.Sprintf("the host %q is not a host name or an IP address", host)
	}
	return ""
}

// Bypass reads the bypass input, items one per line or separated by commas or ;, and returns them
// joined by ; as Windows keeps them; "" when the input is empty.
func Bypass(input string) (string, error) {
	var out []string
	for _, b := range strings.FieldsFunc(task.Input(input), func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' }) {
		b = strings.TrimSpace(b)
		switch {
		case b == "":
		case strings.EqualFold(b, "<local>"), strings.EqualFold(b, "<-loopback>"):
			out = append(out, strings.ToLower(b))
		case !bypassItem.MatchString(b):
			return "", fmt.Errorf("the input %s holds %q; give host names, addresses or patterns such as *.example.com or 10.*, or <local>", input, b)
		default:
			out = append(out, b)
		}
	}
	return strings.Join(out, ";"), nil
}
