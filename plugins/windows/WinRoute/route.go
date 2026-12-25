// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/ready"
)

// route is one static IPv4 route as Windows keeps it across restarts.
type route struct {
	dest    netip.Prefix
	gateway netip.Addr
	metric  int
}

func (r route) String() string {
	return fmt.Sprintf("%s through %s with metric %d", r.dest, r.gateway, r.metric)
}

// mask is the destination's subnet mask in dotted form, as route.exe and the registry write it.
func (r route) mask() string { return net.IP(net.CIDRMask(r.dest.Bits(), 32)).String() }

// routes lists the routes Windows keeps across restarts; Add and Delete are the only calls that change anything.
type routes interface {
	List() ([]route, error)
	Add(route) error
	Delete(route) error
	// Ready fails when the agent cannot change the routes; it is checked before a change, so a refused step reports none.
	Ready() error
}

var errAdmin = errors.New("this change needs an agent running as administrator")

// maxMetric is the largest metric route.exe takes.
const maxMetric = 9999

func run(r *task.Run, open func() routes) error {
	want, state, err := inputs()
	if err != nil {
		return err
	}
	rt := open()
	list, err := rt.List()
	if err != nil {
		return err
	}
	var same []route // kept routes to the destination, through the gateway when one is given
	for _, x := range list {
		if x.dest == want.dest && (!want.gateway.IsValid() || x.gateway == want.gateway) {
			same = append(same, x)
		}
	}
	if state == "absent" {
		if len(same) == 0 {
			task.Log("No kept route to %s matches; nothing to remove", want.dest)
		}
		for _, x := range same {
			if err := ready.Change(r, "remove the route to "+x.String(), rt.Ready, func() error { return rt.Delete(x) }); err != nil {
				return err
			}
		}
		return nil
	}
	if len(same) == 1 && same[0] == want {
		task.Log("The route to %s is already kept", want)
		return nil
	}
	// Windows removes a route by destination and gateway, so every copy goes before the one wanted is added.
	for _, x := range same {
		if err := ready.Change(r, "remove the route to "+x.String()+", as its metric differs", rt.Ready, func() error { return rt.Delete(x) }); err != nil {
			return err
		}
	}
	return ready.Change(r, "add the route to "+want.String()+", kept across restarts", rt.Ready, func() error { return rt.Add(want) })
}

// inputs reads and checks every input before anything is read from the machine.
func inputs() (route, string, error) {
	var want route
	dest, err := task.Required("destination")
	if err != nil {
		return want, "", err
	}
	if want.dest, err = network(dest); err != nil {
		return want, "", err
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return want, "", err
	}
	if state == "" {
		state = "present"
	}
	switch gw := task.Input("gateway"); {
	case gw != "":
		if want.gateway, err = gateway(gw); err != nil {
			return want, "", err
		}
	case state == "present":
		return want, "", errors.New("the input gateway is required when state is present")
	}
	if want.metric, err = task.Int("metric", 1); err != nil {
		return want, "", err
	}
	if want.metric < 1 || want.metric > maxMetric {
		return want, "", fmt.Errorf("the input metric is %d; give 1 to %d", want.metric, maxMetric)
	}
	return want, state, nil
}

// network parses the destination: IPv4 CIDR, host part zero, never the default route.
func network(v string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(v)
	if err != nil || !p.Addr().Is4() {
		return p, fmt.Errorf("the input destination is %q; give an IPv4 network in CIDR form, such as 10.20.0.0/16", v)
	}
	if p != p.Masked() {
		return p, fmt.Errorf("the input destination is %q; its host part is not zero, give %s", v, p.Masked())
	}
	if p.Bits() == 0 {
		return p, fmt.Errorf("the input destination is %q, the default route; this task never adds, replaces or removes it", v)
	}
	return p, nil
}

// gateway parses the next router: one IPv4 unicast address.
func gateway(v string) (netip.Addr, error) {
	a, err := netip.ParseAddr(v)
	if err != nil || !a.Is4() || a.Zone() != "" {
		return a, fmt.Errorf("the input gateway is %q; give an IPv4 address, such as 192.168.1.1", v)
	}
	if a.IsUnspecified() || a.IsLoopback() || a.IsMulticast() || a == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return a, fmt.Errorf("the input gateway is %q; give the unicast address of a router", v)
	}
	return a, nil
}

// parseKept reads one value name under the PersistentRoutes key: destination,mask,gateway,metric.
// ok is false for a name in another form, which the task leaves alone.
func parseKept(name string) (route, bool) {
	f := strings.Split(name, ",")
	if len(f) != 4 {
		return route{}, false
	}
	dest, err1 := netip.ParseAddr(f[0])
	mask, err2 := netip.ParseAddr(f[1])
	gw, err3 := netip.ParseAddr(f[2])
	metric, err4 := strconv.Atoi(f[3])
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil || !dest.Is4() || !mask.Is4() || !gw.Is4() {
		return route{}, false
	}
	m := mask.As4()
	ones, bits := net.IPMask(m[:]).Size()
	if bits != 32 {
		return route{}, false
	}
	return route{netip.PrefixFrom(dest, ones), gw, metric}, true
}
