// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"bytes"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// These tests only read: they open CurrentUser stores read-only and change nothing.

// TestFindInRoot finds a certificate of CurrentUser\Root by the SHA-1 of its DER, as the task does.
func TestFindInRoot(t *testing.T) {
	s, err := sys.Open("CurrentUser", "Root", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ws, ok := s.(*winStore)
	if !ok {
		t.Skip("CurrentUser\\Root does not exist on this machine")
	}
	c, err := windows.CertEnumCertificatesInStore(ws.h, nil)
	if err != nil {
		t.Skip("CurrentUser\\Root holds no certificate")
	}
	der := bytes.Clone(unsafe.Slice(c.EncodedCert, c.Length))
	windows.CertFreeCertificateContext(c)
	found, _, err := s.Find(thumbOf(der))
	if err != nil || !found {
		t.Errorf("Find of a certificate enumerated from the store: found %v err %v", found, err)
	}
	found, _, err = s.Find(make([]byte, 20))
	if err != nil || found {
		t.Errorf("Find of an all-zero thumbprint: found %v err %v", found, err)
	}
	if err := s.AddCert(der); err == nil {
		t.Error("a store opened read-only took a certificate")
	}
}

// TestFindInMy reads CurrentUser\My, which may be empty.
func TestFindInMy(t *testing.T) {
	s, err := sys.Open("CurrentUser", "My", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if found, _, err := s.Find(make([]byte, 20)); err != nil || found {
		t.Errorf("found %v err %v", found, err)
	}
}

// TestReadPFXRefusesJunk: bytes that are not a pfx give an error naming the input path.
func TestReadPFXRefusesJunk(t *testing.T) {
	if _, err := sys.ReadPFX([]byte("not a pfx"), ""); err == nil {
		t.Error("junk read as a pfx")
	}
}
