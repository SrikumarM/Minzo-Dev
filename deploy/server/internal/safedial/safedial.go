// SPDX-License-Identifier: Apache-2.0

// Package safedial guards outbound requests to a user-named host against reaching the loopback
// interface, a link-local address (the cloud metadata endpoint 169.254.169.254 among them), a
// multicast group or the unspecified address. It is the server-side defence against SSRF on the
// routes that fetch a URL a user supplies - a service connection, a connection test, an artifact
// S3 endpoint - which otherwise dial whatever address the user names.
//
// Private ranges are deliberately allowed: an on-prem git host, object store or internal API often
// lives on one, and refusing them would break the product's main deployment. The guard runs on the
// address the resolver returned, so a hostname that resolves to a forbidden address is refused as
// well, which closes DNS rebinding.
package safedial

import (
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"syscall"
	"time"
)

// off disables the guard for a test binary that must reach a loopback test server. Production never
// sets it; a test flips it through SetForTest, and a test of the guard itself flips it back.
var off atomic.Bool

// SetForTest turns the guard off (disabled true) or on. It exists only so a test package whose
// servers listen on loopback can let the dialer reach them; nothing in production calls it.
func SetForTest(disabled bool) { off.Store(disabled) }

// Forbidden reports whether an outbound request must not reach ip.
func Forbidden(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

// Control is a net.Dialer.Control that refuses a forbidden resolved address. address is host:port
// with the host already resolved to an IP, so the check sees what the socket would connect to.
func Control(_, address string, _ syscall.RawConn) error {
	if off.Load() {
		return nil
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || Forbidden(ip) {
		return errors.New("the address is not allowed")
	}
	return nil
}

// Dialer returns a net.Dialer that refuses a forbidden address, with timeout as its connect timeout.
func Dialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout, Control: Control}
}
