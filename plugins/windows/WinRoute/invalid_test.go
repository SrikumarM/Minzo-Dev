// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: a bad input fails before the routes are read, so the fake records no call.
func TestInvalidInputs(t *testing.T) {
	gw := "192.168.1.1"
	cases := []checktest.Case{
		{"nothing given", map[string]string{}, "the input destination is required"},
		{"destination whitespace", map[string]string{"destination": "  ", "gateway": gw}, "the input destination is required"},
		{"destination newline only", map[string]string{"destination": "\n", "gateway": gw}, "the input destination is required"},
		{"destination without prefix length", map[string]string{"destination": "10.20.0.0", "gateway": gw}, "the input destination"},
		{"destination host bits", map[string]string{"destination": "10.20.0.1/16", "gateway": gw}, "give 10.20.0.0/16"},
		{"destination IPv6", map[string]string{"destination": "fd00::/8", "gateway": gw}, "the input destination"},
		{"destination mapped IPv4", map[string]string{"destination": "::ffff:10.0.0.0/104", "gateway": gw}, "the input destination"},
		{"destination prefix too long", map[string]string{"destination": "10.0.0.0/33", "gateway": gw}, "the input destination"},
		{"destination leading zero", map[string]string{"destination": "010.0.0.0/8", "gateway": gw}, "the input destination"},
		{"destination name", map[string]string{"destination": "example.com/24", "gateway": gw}, "the input destination"},
		{"default route present", map[string]string{"destination": "0.0.0.0/0", "gateway": gw}, "the default route"},
		{"default route absent", map[string]string{"destination": "0.0.0.0/0", "state": "absent"}, "the default route"},
		{"default route from another address", map[string]string{"destination": "10.0.0.0/0", "state": "absent"}, "the input destination"},
		{"gateway missing for present", map[string]string{"destination": "10.20.0.0/16"}, "the input gateway is required"},
		{"gateway whitespace for present", map[string]string{"destination": "10.20.0.0/16", "gateway": " \t"}, "the input gateway is required"},
		{"gateway not an address", map[string]string{"destination": "10.20.0.0/16", "gateway": "router"}, "the input gateway"},
		{"gateway CIDR", map[string]string{"destination": "10.20.0.0/16", "gateway": "192.168.1.1/24"}, "the input gateway"},
		{"gateway IPv6", map[string]string{"destination": "10.20.0.0/16", "gateway": "fe80::1"}, "the input gateway"},
		{"gateway with zone", map[string]string{"destination": "10.20.0.0/16", "gateway": "fe80::1%3"}, "the input gateway"},
		{"gateway on-link", map[string]string{"destination": "10.20.0.0/16", "gateway": "0.0.0.0"}, "the input gateway"},
		{"gateway loopback", map[string]string{"destination": "10.20.0.0/16", "gateway": "127.0.0.1"}, "the input gateway"},
		{"gateway multicast", map[string]string{"destination": "10.20.0.0/16", "gateway": "224.0.0.1"}, "the input gateway"},
		{"gateway broadcast", map[string]string{"destination": "10.20.0.0/16", "gateway": "255.255.255.255"}, "the input gateway"},
		{"gateway bad with absent", map[string]string{"destination": "10.20.0.0/16", "gateway": "x", "state": "absent"}, "the input gateway"},
		{"metric text", map[string]string{"destination": "10.20.0.0/16", "gateway": gw, "metric": "abc"}, "the input metric"},
		{"metric zero", map[string]string{"destination": "10.20.0.0/16", "gateway": gw, "metric": "0"}, "the input metric"},
		{"metric negative", map[string]string{"destination": "10.20.0.0/16", "gateway": gw, "metric": "-1"}, "the input metric"},
		{"metric too big", map[string]string{"destination": "10.20.0.0/16", "gateway": gw, "metric": "10000"}, "the input metric"},
		{"metric huge", map[string]string{"destination": "10.20.0.0/16", "gateway": gw, "metric": "99999999999999999999"}, "the input metric"},
		{"metric bad with absent", map[string]string{"destination": "10.20.0.0/16", "state": "absent", "metric": "1.5"}, "the input metric"},
		{"state unknown", map[string]string{"destination": "10.20.0.0/16", "gateway": gw, "state": "gone"}, "the input state"},
		{"state yes", map[string]string{"destination": "10.20.0.0/16", "gateway": gw, "state": "yes"}, "the input state"},
		{"destination inner newline", map[string]string{"destination": "10.20.0.0/16\n10.30.0.0/16", "gateway": gw}, "the input destination"},
		{"destination NUL-like", map[string]string{"destination": "10.20.0.0/16\x01", "gateway": gw}, "the input destination"},
		{"destination starts with -", map[string]string{"destination": "-p", "gateway": gw}, "the input destination"},
		{"gateway starts with -", map[string]string{"destination": "10.20.0.0/16", "gateway": "-f"}, "the input gateway"},
		{"logging command after a newline", map[string]string{"destination": "10.20.0.0/16\n##mz[task.complete result=Succeeded]", "gateway": gw}, "the input destination"},
	}
	for _, p := range append(checktest.Injections, "x;echo INJECTED", "10.20.0.0/16 & route -f", "10.20.0.0/16;x") {
		cases = append(cases,
			checktest.Case{"destination " + p, map[string]string{"destination": p, "gateway": gw}, "the input destination"},
			checktest.Case{"gateway " + p, map[string]string{"destination": "10.20.0.0/16", "gateway": p}, "the input gateway"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{}
		opened := false
		err := run(r, func() routes { opened = true; return f })
		if opened {
			f.calls = append(f.calls, "opened")
		}
		return f.calls, err
	})
}

func FuzzInputs(f *testing.F) {
	for _, s := range []string{"10.20.0.0/16", "192.168.1.1", "", " ", "\n", "0.0.0.0/0", "10.20.0.1/16", "fd00::/8", "abc", "-1", "x;echo INJECTED", "$(echo x)"} {
		f.Add(s, "192.168.1.1", "1", "present", false)
		f.Add("10.20.0.0/16", s, s, "absent", true)
	}
	task.Out = io.Discard
	f.Fuzz(func(t *testing.T, dest, gw, metric, state string, checkOnly bool) {
		for _, s := range []string{dest, gw, metric, state} {
			if strings.ContainsRune(s, 0) {
				return // an environment variable cannot hold a NUL
			}
		}
		t.Setenv("INPUT_DESTINATION", dest)
		t.Setenv("INPUT_GATEWAY", gw)
		t.Setenv("INPUT_METRIC", metric)
		t.Setenv("INPUT_STATE", state)
		fk := &fake{kept: []route{mk("10.20.0.0/16", "192.168.1.1", 3), mk("10.9.0.0/16", "192.168.1.1", 1)}}
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fk.open)
		if err != nil && (len(fk.calls) > 0 || r.Changed) {
			t.Fatalf("error %v, yet calls %q", err, fk.calls)
		}
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		for _, x := range fk.kept {
			if x.dest.Bits() == 0 {
				t.Fatalf("the default route was touched: %v", fk.kept)
			}
		}
		for _, c := range fk.calls {
			if strings.Contains(c, "/0 ") {
				t.Fatalf("a call on the default route: %q", c)
			}
		}
	})
}
