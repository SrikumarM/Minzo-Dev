// SPDX-License-Identifier: Apache-2.0

package secrets

import (
	"bytes"
	"testing"
)

const purpose = "connection.auth"

func sealer(t *testing.T) *Sealer {
	t.Helper()
	s, err := New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSealOpen(t *testing.T) {
	s := sealer(t)
	plain := []byte(`{"token":"pat-123"}`)
	sealed := s.Seal(purpose, plain)
	// The stored format: version 1, a 12-byte nonce, then the ciphertext with its 16-byte tag.
	if sealed[0] != 1 || len(sealed) != 1+12+len(plain)+16 || bytes.Contains(sealed, plain) {
		t.Fatalf("sealed %x", sealed)
	}
	got, err := s.Open(purpose, sealed)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("open: %q, %v", got, err)
	}
	if again := s.Seal(purpose, plain); bytes.Equal(again, sealed) {
		t.Fatal("two seals of one value are equal")
	}
}

func TestOpenFails(t *testing.T) {
	s := sealer(t)
	sealed := s.Seal(purpose, []byte("hook-secret"))
	if _, err := s.Open("connection.webhookSecret", sealed); err == nil {
		t.Error("opened with another purpose")
	}
	for i := range sealed {
		flipped := bytes.Clone(sealed)
		flipped[i] ^= 1
		if _, err := s.Open(purpose, flipped); err == nil {
			t.Errorf("opened with byte %d flipped", i)
		}
	}
	unknown := bytes.Clone(sealed)
	unknown[0] = 2
	if _, err := s.Open(purpose, unknown); err == nil {
		t.Error("opened an unknown version")
	}
	for _, short := range [][]byte{nil, sealed[:1], sealed[:13]} {
		if _, err := s.Open(purpose, short); err == nil {
			t.Errorf("opened %d bytes", len(short))
		}
	}
	for _, p := range []string{RunVariablePurpose, VariableGroupPurpose, SecureFilePurpose} {
		if _, err := s.Open(p, sealed); err == nil {
			t.Errorf("opened as %s", p)
		}
		if _, err := s.Open(purpose, s.Seal(p, []byte("x"))); err == nil {
			t.Errorf("a value sealed as %s opened as %s", p, purpose)
		}
	}
	other, _ := New(bytes.Repeat([]byte{8}, 32))
	if _, err := other.Open(purpose, sealed); err == nil {
		t.Error("opened with another key")
	}
}

func TestNewKeySize(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33} {
		if _, err := New(make([]byte, n)); err == nil {
			t.Errorf("accepted a %d-byte key", n)
		}
	}
}
