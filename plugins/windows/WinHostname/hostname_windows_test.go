// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import "testing"

// TestReadRealNames only reads: the active and pending names and the domain membership. It never renames.
func TestReadRealNames(t *testing.T) {
	h, err := open()
	if err != nil {
		t.Fatal(err)
	}
	active, err := h.Active()
	if err != nil || active == "" {
		t.Fatalf("Active: %q, %v", active, err)
	}
	pending, err := h.Pending()
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	joined, domain, err := h.DomainJoined()
	if err != nil {
		t.Fatalf("DomainJoined: %v", err)
	}
	t.Logf("active %q, pending %q, joined %v %q", active, pending, joined, domain)
}
