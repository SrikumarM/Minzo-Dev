// SPDX-License-Identifier: Apache-2.0

package protocol

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
)

// TestSealSecrets: a blob opens with the agent's key for its own dispatch and agent only, and a
// changed blob opens nowhere.
func TestSealSecrets(t *testing.T) {
	key, _ := ecdh.X25519().GenerateKey(rand.Reader)
	other, _ := ecdh.X25519().GenerateKey(rand.Reader)
	plain := []byte(`{"secrets":{"S":"value-of-s"},"auth":{}}`)
	blob, err := SealSecrets(key.PublicKey().Bytes(), 7, 3, plain)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(blob, "value-of-s") {
		t.Fatal("the blob holds the plaintext")
	}
	if got, err := OpenSecrets(key, 7, 3, blob); err != nil || string(got) != string(plain) {
		t.Fatalf("open: %q, %v", got, err)
	}
	ct, _ := base64.RawStdEncoding.DecodeString(blob)
	ct[len(ct)-1] ^= 1
	for name, c := range map[string]struct {
		key             *ecdh.PrivateKey
		dispatch, agent int64
		blob            string
	}{
		"other dispatch": {key, 8, 3, blob},
		"other agent":    {key, 7, 4, blob},
		"other key":      {other, 7, 3, blob},
		"changed":        {key, 7, 3, base64.RawStdEncoding.EncodeToString(ct)},
		"not base64":     {key, 7, 3, "!!"},
	} {
		if got, err := OpenSecrets(c.key, c.dispatch, c.agent, c.blob); err == nil {
			t.Errorf("%s opened: %q", name, got)
		}
	}
}

// TestParseSealKey: only a base64 32-byte X25519 key that is not of low order is taken.
func TestParseSealKey(t *testing.T) {
	key, _ := ecdh.X25519().GenerateKey(rand.Reader)
	good := base64.RawStdEncoding.EncodeToString(key.PublicKey().Bytes())
	if k, err := ParseSealKey(good); err != nil || !k.Equal(key.PublicKey()) {
		t.Fatalf("good key: %v", err)
	}
	one := make([]byte, 32)
	one[0] = 1 // the point u = 1 has order 1 or 4
	for name, s := range map[string]string{
		"empty":     "",
		"short":     base64.RawStdEncoding.EncodeToString(make([]byte, 31)),
		"long":      base64.RawStdEncoding.EncodeToString(make([]byte, 33)),
		"padded":    base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()),
		"zero":      base64.RawStdEncoding.EncodeToString(make([]byte, 32)),
		"low order": base64.RawStdEncoding.EncodeToString(one),
		"garbage":   "not a key at all, not base64!",
	} {
		if _, err := ParseSealKey(s); err == nil {
			t.Errorf("%s key accepted", name)
		}
	}
}
