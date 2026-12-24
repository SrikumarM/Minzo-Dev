// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// readOnly wraps the real clock and fails the test if anything tries to set the time zone.
type readOnly struct {
	clock
	t *testing.T
}

func (r readOnly) Set(id string) error {
	r.t.Fatalf("Set(%q) called on the real machine", id)
	return nil
}

// TestRealRead reads this machine's zone list and time zone only; it never sets the time zone.
func TestRealRead(t *testing.T) {
	task.Out = io.Discard
	c, err := open()
	if err != nil {
		t.Fatal(err)
	}
	zones, err := c.Zones()
	if err != nil {
		t.Fatal(err)
	}
	if u, ok := find(zones, "UTC"); !ok || u.DST {
		t.Errorf("UTC in the list: %v, has DST %v", ok, u.DST)
	}
	if p, ok := find(zones, "Pacific Standard Time"); !ok || !p.DST {
		t.Errorf("Pacific Standard Time in the list: %v, has DST %v", ok, p.DST)
	}
	for _, z := range zones {
		if _, _, err := parseName(z.ID); err != nil {
			t.Errorf("a real id fails the input check: %v", err)
		}
	}
	cur, err := c.Current()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := find(zones, strings.TrimSuffix(cur, dstOff)); !ok {
		t.Errorf("the current zone %q is not in the list", cur)
	}
	ro := readOnly{c, t}
	// The current zone: nothing to change, also in a real run (Set would fail the test).
	t.Setenv("INPUT_NAME", strings.ToLower(cur))
	r := &task.Run{}
	if err := run(r, ro); err != nil || r.Changed {
		t.Errorf("current zone: err %v changed %v", err, r.Changed)
	}
	// Another zone, check-only: reports a change and sets nothing.
	other := "UTC"
	if strings.EqualFold(cur, "UTC") {
		other = "Pacific Standard Time"
	}
	t.Setenv("INPUT_NAME", other)
	r = &task.Run{CheckOnly: true}
	if err := run(r, ro); err != nil || !r.Changed {
		t.Errorf("checkOnly %s: err %v changed %v", other, err, r.Changed)
	}
}
