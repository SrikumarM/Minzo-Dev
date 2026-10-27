// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ClientAddr returns the address of the client that sent r. It is the TCP peer, unless the peer
// is one of the trusted proxies: then it is the rightmost X-Forwarded-For entry that is not a
// trusted proxy, since entries further left can be forged by the client. An entry that is not
// an address makes the header untrustworthy, and the peer is used.
func ClientAddr(r *http.Request, trusted []netip.Prefix) string {
	peer := parseAddr(r.RemoteAddr)
	if !peer.IsValid() {
		return r.RemoteAddr
	}
	if !inAny(peer, trusted) {
		return peer.String()
	}
	entries := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	client := peer
	for i := len(entries) - 1; i >= 0; i-- {
		a := parseAddr(strings.TrimSpace(entries[i]))
		if !a.IsValid() {
			return peer.String()
		}
		client = a
		if !inAny(a, trusted) {
			break
		}
	}
	return client.String()
}

// parseAddr reads an address with or without a port; it returns the zero Addr on failure.
func parseAddr(s string) netip.Addr {
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}
	}
	return a.Unmap().WithZone("")
}

func inAny(a netip.Addr, ps []netip.Prefix) bool {
	for _, p := range ps {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
