// SPDX-License-Identifier: Apache-2.0

// Package secrets seals values stored in the database with the server master key
// (MZ_MASTER_KEY, AES-256-GCM).
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
)

// The sealing purposes of library secrets and run variables (ADR 0019). The connection purposes
// live in gitprovider (ADR 0014).
const (
	RunVariablePurpose   = "runVariable.value"
	VariableGroupPurpose = "variableGroup.secrets"
	SecureFilePurpose    = "secureFile.content"
	// NotificationURLPurpose seals a notification webhook channel's URL (ADR 0036).
	NotificationURLPurpose = "notification.url"
	// SMTPPasswordPurpose seals the outgoing-email password stored in email_settings (migration 0060).
	SMTPPasswordPurpose = "smtp.password"
)

// version is the first byte of a sealed value. A random 12-byte nonce and the GCM ciphertext
// with its tag follow.
const version = 1

// Sealer seals and opens values with one master key. It is safe for concurrent use.
type Sealer struct {
	aead   cipher.AEAD
	macKey []byte
}

// New returns a Sealer for a 32-byte key.
func New(key []byte) (*Sealer, error) {
	if len(key) != 32 {
		return nil, errors.New("secrets: the master key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	// The AEAD draws the nonce itself and puts it in front of the ciphertext.
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	// A MAC subkey distinct from the AES key, so MAC output never interacts with sealed values.
	macKey := sha256.Sum256(append([]byte("minzo.mac.v1\x00"), key...))
	return &Sealer{aead: aead, macKey: macKey[:]}, nil
}

// MAC returns HMAC-SHA256 of data under a subkey of the master key, binding the purpose. It is a
// keyed, deterministic digest: unlike a bare hash, a reader of the output alone cannot brute-force
// the input offline without the master key.
func (s *Sealer) MAC(purpose string, data []byte) []byte {
	m := hmac.New(sha256.New, s.macKey)
	m.Write([]byte(purpose))
	m.Write([]byte{0})
	m.Write(data)
	return m.Sum(nil)
}

// Seal encrypts plain. The purpose, such as connection.auth, is authenticated with it, so a
// value sealed for one purpose does not open for another.
func (s *Sealer) Seal(purpose string, plain []byte) []byte {
	return s.aead.Seal([]byte{version}, nil, plain, []byte(purpose))
}

// Open decrypts a value from Seal with the same purpose.
func (s *Sealer) Open(purpose string, sealed []byte) ([]byte, error) {
	if len(sealed) == 0 || sealed[0] != version {
		return nil, errors.New("secrets: unknown sealed value version")
	}
	plain, err := s.aead.Open(nil, nil, sealed[1:], []byte(purpose))
	if err != nil {
		return nil, errors.New("secrets: the sealed value does not open with this key and purpose")
	}
	return plain, nil
}

// OpenGroup returns the secret values sealed in a variable group's secrets, none when sealed is
// nil.
func (s *Sealer) OpenGroup(sealed []byte) (map[string]string, error) {
	out := map[string]string{}
	if sealed == nil {
		return out, nil
	}
	plain, err := s.Open(VariableGroupPurpose, sealed)
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal(plain, &out)
}
