// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"bytes"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// readOnly is the real reader with Set refused, so these tests can never change this machine's DNS.
type readOnly struct {
	winDNS
	t *testing.T
}

func (r readOnly) Set(a adapter, f family, s []string) error {
	r.t.Fatalf("Set(%s, %s, %q) called in a read-only test", a.Alias, f, s)
	return nil
}

// TestRealAdapters reads the real adapters and runs checkOnly against them; nothing is changed.
func TestRealAdapters(t *testing.T) {
	all, err := winDNS{}.Adapters()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range all {
		names = append(names, a.Alias)
		t.Logf("%s index %d up %v loopback %v families %v static %q active %q", a.Alias, a.Index, a.Up, a.Loopback, a.Enabled, a.Static, a.Active)
		if a.Index == 0 {
			t.Errorf("%s has no interface index", a.Alias)
		}
	}
	if len(all) == 0 {
		t.Skip("no network adapters")
	}
	cases := []map[string]string{
		{"ADAPTER": "*"},
		{"ADAPTER": "*", "ADDRESSFAMILY": "both", "SERVERS": "192.0.2.53\n2001:db8::53"},
		{"ADAPTER": all[0].Alias, "SERVERS": "192.0.2.53"},
	}
	for _, n := range names {
		if n == "Wi-Fi" {
			cases = append(cases, map[string]string{"ADAPTER": "wi-fi", "SERVERS": "192.0.2.53,192.0.2.54"}, map[string]string{"ADAPTER": "Wi-Fi"})
		}
	}
	for _, in := range cases {
		t.Run(in["ADAPTER"]+" "+in["SERVERS"], func(t *testing.T) {
			out := &bytes.Buffer{}
			task.Out = out
			for k, v := range in {
				t.Setenv("INPUT_"+k, v)
			}
			r := &task.Run{CheckOnly: true}
			err := run(r, readOnly{t: t})
			if err != nil && !strings.Contains(err.Error(), "turned off") && !strings.Contains(err.Error(), "no connected adapter") {
				t.Fatal(err)
			}
			t.Logf("changed %v err %v\n%s", r.Changed, err, out)
		})
	}
	t.Run("unknown adapter", func(t *testing.T) {
		task.Out = &bytes.Buffer{}
		t.Setenv("INPUT_ADAPTER", "mz-no-such-adapter")
		err := run(&task.Run{CheckOnly: true}, readOnly{t: t})
		if err == nil || !strings.Contains(err.Error(), "no network adapter has that name") {
			t.Fatalf("err %v", err)
		}
	})
}
