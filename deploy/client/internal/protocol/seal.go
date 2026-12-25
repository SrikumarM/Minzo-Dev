// SPDX-License-Identifier: Apache-2.0

package protocol

import (
	"crypto/ecdh"
	"crypto/hpke"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
)

// Sealed is the plaintext of a job message's sealed field: the claim's secrets and the auth of
// each of its connections, by connection name (docs/api/agent-protocol.md#sealed-secrets). The
// message itself then carries secrets: {} and every connection with auth: {}.
type Sealed struct {
	Secrets json.RawMessage            `json:"secrets"`
	Auth    map[string]json.RawMessage `json:"auth"`
}

// SealKeyRequest is the body of POST /seal-key.
type SealKeyRequest struct {
	SealKey string `json:"sealKey"`
}

// The sealed field is HPKE base mode with DHKEM(X25519, HKDF-SHA256), HKDF-SHA256 and
// AES-256-GCM, single shot, as base64 (raw standard) of the encapsulated key and the ciphertext.
var (
	sealKDF  = hpke.HKDFSHA256()
	sealAEAD = hpke.AES256GCM()
)

// sealInfo is the HPKE info of a sealed field: it binds the blob to one dispatch and one agent,
// so it opens for no other job and no other agent.
func sealInfo(dispatch, agent int64) []byte {
	return []byte("minzo claim seal v1\ndispatch " + strconv.FormatInt(dispatch, 10) + "\nagent " + strconv.FormatInt(agent, 10))
}

// ParseSealKey reads an agent's seal key, base64 (raw standard) of 32 bytes: an X25519 public key
// that is not a low-order point, which would make every shared secret zero.
func ParseSealKey(s string) (*ecdh.PublicKey, error) {
	b, err := base64.RawStdEncoding.DecodeString(s)
	if err != nil || len(b) != 32 {
		return nil, errors.New("sealKey must be a base64 X25519 public key")
	}
	k, err := ecdh.X25519().NewPublicKey(b)
	if err != nil {
		return nil, errors.New("sealKey must be a base64 X25519 public key")
	}
	probe, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	if _, err := probe.ECDH(k); err != nil {
		return nil, errors.New("sealKey is not a usable X25519 public key")
	}
	return k, nil
}

// SealSecrets seals plain to the agent's seal key (its 32 bytes) for dispatch and agent.
func SealSecrets(key []byte, dispatch, agent int64, plain []byte) (string, error) {
	pub, err := ecdh.X25519().NewPublicKey(key)
	if err != nil {
		return "", err
	}
	pk, err := hpke.NewDHKEMPublicKey(pub)
	if err != nil {
		return "", err
	}
	ct, err := hpke.Seal(pk, sealKDF, sealAEAD, sealInfo(dispatch, agent), plain)
	if err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(ct), nil
}

// OpenSecrets opens a sealed field with the agent's seal key. It fails for a blob sealed to
// another key, for another dispatch or agent, or changed on the way.
func OpenSecrets(key *ecdh.PrivateKey, dispatch, agent int64, sealed string) ([]byte, error) {
	ct, err := base64.RawStdEncoding.DecodeString(sealed)
	if err != nil {
		return nil, errors.New("the sealed secrets are not base64")
	}
	sk, err := hpke.NewDHKEMPrivateKey(key)
	if err != nil {
		return nil, err
	}
	plain, err := hpke.Open(sk, sealKDF, sealAEAD, sealInfo(dispatch, agent), ct)
	if err != nil {
		return nil, errors.New("the sealed secrets do not open with this agent's seal key: sealed to another key, for another job, or changed on the way")
	}
	return plain, nil
}
