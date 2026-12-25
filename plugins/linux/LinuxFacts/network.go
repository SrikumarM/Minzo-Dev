// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/binary"
	"encoding/hex"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// factKey makes an interface name usable as a fact name: bytes outside A-Z, a-z, 0-9 and _ become _.
func factKey(name string) string {
	b := []byte(name)
	for i, c := range b {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_') {
			b[i] = '_'
		}
	}
	return string(b)
}

func ifaceType(h host, i iface) string {
	switch {
	case i.loopback:
		return "loopback"
	case h.exists("/sys/class/net/" + i.name + "/bridge"):
		return "bridge"
	case h.exists("/sys/class/net/" + i.name + "/bonding"):
		return "bonding"
	case h.read("/sys/class/net/"+i.name+"/type") == "1":
		return "ether"
	}
	return "unknown"
}

func v4Fact(p netip.Prefix) map[string]any {
	mask := net.CIDRMask(p.Bits(), 32)
	a := p.Addr().As4()
	bc := make(net.IP, 4)
	for i := range 4 {
		bc[i] = a[i] | ^mask[i]
	}
	return map[string]any{"address": p.Addr().String(), "netmask": net.IP(mask).String(),
		"network": p.Masked().Addr().String(), "broadcast": bc.String(), "prefix": strconv.Itoa(p.Bits())}
}

func v6Scope(a netip.Addr) string {
	switch {
	case a.IsLoopback():
		return "host"
	case a.IsLinkLocalUnicast():
		return "link"
	}
	return "global"
}

// network gathers the interfaces with their addresses, and the default IPv4 and IPv6 routes.
func network(h host, _ inputs, f map[string]any) {
	list, err := h.ifaces()
	if err != nil {
		task.Warning("Network facts are left out: " + err.Error())
		return
	}
	names := []string{}
	all4, all6 := []string{}, []string{}
	byName := map[string]map[string]any{}
	for _, i := range list {
		d := map[string]any{"device": i.name, "active": i.up, "mtu": i.mtu, "type": ifaceType(h, i)}
		if fl, err := strconv.ParseUint(strings.TrimPrefix(h.read("/sys/class/net/"+i.name+"/flags"), "0x"), 16, 32); err == nil {
			d["promisc"] = fl&0x100 != 0 // IFF_PROMISC
		}
		if i.mac != "" {
			d["macaddress"] = i.mac
		}
		var v4s []map[string]any
		v6s := []map[string]any{}
		for _, p := range i.addrs {
			if !p.IsValid() {
				continue
			}
			if p.Addr().Is4() || p.Addr().Is4In6() {
				p = netip.PrefixFrom(p.Addr().Unmap(), min(p.Bits(), 32))
				v4s = append(v4s, v4Fact(p))
				if !p.Addr().IsLoopback() {
					all4 = append(all4, p.Addr().String())
				}
				continue
			}
			v6s = append(v6s, map[string]any{"address": p.Addr().String(), "prefix": strconv.Itoa(p.Bits()), "scope": v6Scope(p.Addr())})
			if !p.Addr().IsLoopback() {
				all6 = append(all6, p.Addr().String())
			}
		}
		if len(v4s) > 0 {
			d["ipv4"] = v4s[0]
			if len(v4s) > 1 {
				d["ipv4_secondaries"] = v4s[1:]
			}
		}
		if len(v6s) > 0 {
			d["ipv6"] = v6s
		}
		names = append(names, i.name)
		byName[i.name] = d
		if k := factKey(i.name); f[k] != nil { // a real fact keeps its name; the device stays in interfaces
			task.Warning("The interface " + i.name + " has no fact of its own: " + k + " is already a fact")
		} else {
			f[k] = d
		}
	}
	f["interfaces"], f["all_ipv4_addresses"], f["all_ipv6_addresses"] = names, all4, all6

	def4 := map[string]any{}
	if gw, dev := defaultRoute4(h.read("/proc/net/route")); dev != "" {
		def4["gateway"], def4["interface"], def4["alias"] = gw, dev, dev
		if d := byName[dev]; d != nil {
			if v4, ok := d["ipv4"].(map[string]any); ok {
				for k, v := range v4 {
					def4[k] = v
				}
			}
			copyKeys(def4, d, "macaddress", "mtu", "type")
		}
	}
	def6 := map[string]any{}
	if gw, dev := defaultRoute6(h.read("/proc/net/ipv6_route")); dev != "" {
		def6["gateway"], def6["interface"] = gw, dev
		if d := byName[dev]; d != nil {
			if v6, ok := d["ipv6"].([]map[string]any); ok {
				for _, a := range v6 {
					if a["scope"] == "global" {
						copyKeys(def6, a, "address", "prefix", "scope")
						break
					}
				}
			}
			copyKeys(def6, d, "macaddress", "mtu", "type")
		}
	}
	f["default_ipv4"], f["default_ipv6"] = def4, def6
}

func copyKeys(dst, src map[string]any, keys ...string) {
	for _, k := range keys {
		if v, ok := src[k]; ok {
			dst[k] = v
		}
	}
}

// defaultRoute4 finds the default route with a gateway and the lowest metric in /proc/net/route,
// whose addresses are 32-bit hex in the kernel's (little endian) byte order.
func defaultRoute4(table string) (gateway, dev string) {
	best := -1
	for _, line := range strings.Split(table, "\n") {
		// Iface Destination Gateway Flags RefCnt Use Metric Mask ...
		w := strings.Fields(line)
		if len(w) < 8 || w[1] != "00000000" || w[7] != "00000000" {
			continue
		}
		flags, err1 := strconv.ParseUint(w[3], 16, 32)
		metric, err2 := strconv.Atoi(w[6])
		gw, err3 := hex.DecodeString(w[2])
		if err1 != nil || err2 != nil || err3 != nil || len(gw) != 4 || flags&0x3 != 0x3 { // RTF_UP|RTF_GATEWAY
			continue
		}
		if best < 0 || metric < best {
			best = metric
			var a [4]byte
			binary.LittleEndian.PutUint32(a[:], binary.BigEndian.Uint32(gw))
			gateway, dev = netip.AddrFrom4(a).String(), w[0]
		}
	}
	return gateway, dev
}

// defaultRoute6 finds the ::/0 route with a next hop and the lowest metric in /proc/net/ipv6_route.
func defaultRoute6(table string) (gateway, dev string) {
	var best uint64
	found := false
	zero := strings.Repeat("0", 32)
	for _, line := range strings.Split(table, "\n") {
		// dest destprefix src srcprefix nexthop metric refcnt use flags device
		w := strings.Fields(line)
		if len(w) < 10 || w[0] != zero || w[1] != "00" || w[4] == zero || w[9] == "lo" {
			continue
		}
		metric, err1 := strconv.ParseUint(w[5], 16, 32)
		b, err2 := hex.DecodeString(w[4])
		if err1 != nil || err2 != nil || len(b) != 16 {
			continue
		}
		if !found || metric < best {
			found, best = true, metric
			gateway, dev = netip.AddrFrom16([16]byte(b)).String(), w[9]
		}
	}
	return gateway, dev
}
