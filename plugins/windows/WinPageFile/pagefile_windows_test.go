// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"os"
	"testing"
)

// TestRealRead only reads: the page file settings through CIM, and the type of the system drive.
// It never changes a setting; the changing scripts are tested on a separate admin agent.
func TestRealRead(t *testing.T) {
	p := open()
	st, err := p.Read()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("automatic %v, files %+v", st.Automatic, st.Files)
	if st.Automatic && len(st.Files) > 0 {
		t.Logf("note: per-drive settings listed while automatic management is on")
	}
	sys := os.Getenv("SystemDrive")
	if sys == "" {
		sys = "C:"
	}
	if fixed, err := p.FixedDrive(sys); err != nil || !fixed {
		t.Errorf("FixedDrive(%s) = %v, %v; want a fixed disk", sys, fixed, err)
	}
	if fixed, _ := p.FixedDrive("B:"); fixed {
		t.Log("B: is a fixed disk on this machine")
	}
}
