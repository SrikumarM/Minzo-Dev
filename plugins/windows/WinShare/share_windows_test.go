// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// TestWindowsReads reads this machine's ADMIN$ share and well-known accounts; it changes nothing.
func TestWindowsReads(t *testing.T) {
	if testing.Short() {
		t.Skip("starts PowerShell")
	}
	s := winShares{}
	found, err := s.Find("admin$")
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || !found[0].Special || !strings.EqualFold(found[0].Path, os.Getenv("SystemRoot")) {
		t.Fatalf("ADMIN$: %+v", found)
	}
	var admins bool
	for _, a := range found[0].Access {
		admins = admins || a.SID == "S-1-5-32-544" && a.Type == "Allow" && a.Right == "Full"
	}
	if !admins {
		t.Errorf("ADMIN$ access %+v, want Administrators full", found[0].Access)
	}
	for account, sid := range map[string]string{`BUILTIN\Administrators`: "S-1-5-32-544", "Everyone": "S-1-1-0"} {
		if m, err := s.Resolve(account); err != nil || m.SID != sid {
			t.Errorf("%s: %+v %v", account, m, err)
		}
	}
	if _, err := s.Resolve("MinzoNoSuchAccount"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("missing account: %v", err)
	}
}

// TestWindowsCheckOnly runs the task in checkOnly against the real ADMIN$ share in its state: nothing to
// change. No changing call is reachable in checkOnly; the refusal to change it is tested on the fake.
func TestWindowsCheckOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("starts PowerShell")
	}
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "ADMIN$")
	t.Setenv("INPUT_PATH", os.Getenv("SystemRoot"))
	t.Setenv("INPUT_FULLACCESS", `BUILTIN\Administrators, BUILTIN\Backup Operators, NT AUTHORITY\INTERACTIVE`)
	r := &task.Run{CheckOnly: true}
	if err := run(r, winShares{}); err != nil || r.Changed {
		t.Errorf("kept: err %v changed %v", err, r.Changed)
	}
}
