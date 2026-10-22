// SPDX-License-Identifier: Apache-2.0

// Package auth hashes and checks passwords, makes session ids, API tokens and one-time
// passwords, finds the client address behind trusted proxies, and turns a request's credential
// into a user (docs/rbac.md, ADR 0012).
package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

// The argon2id parameters for new hashes (the OWASP minimum).
const (
	memoryKiB = 19456
	passes    = 2
	threads   = 1
	saltLen   = 16
	keyLen    = 32
)

// Caps on the parameters read back from a stored hash, so a tampered row cannot make one check
// take gigabytes of memory.
const (
	maxMemoryKiB = 256 * 1024
	maxPasses    = 10
	maxThreads   = 8
	maxKeyLen    = 64
)

// slots bounds the hashes computed at once; each takes memoryKiB of memory.
var slots = make(chan struct{}, 4)

// ErrBadHash is returned for a stored hash that is not an argon2id string within the caps.
var ErrBadHash = errors.New("password hash is not a supported argon2id string")

// HashPassword returns the argon2id hash of password as a PHC string.
func HashPassword(ctx context.Context, password string) (string, error) {
	salt := make([]byte, saltLen)
	rand.Read(salt)
	key, err := derive(ctx, password, salt, memoryKiB, passes, threads, keyLen)
	if err != nil {
		return "", err
	}
	b64 := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, memoryKiB, passes, threads, b64(salt), b64(key)), nil
}

// CheckPassword reports whether password matches hash. An empty hash, for a user that does not
// exist, is checked against a fixed dummy hash, so an unknown username costs the same time as a
// wrong password.
func CheckPassword(ctx context.Context, hash, password string) (bool, error) {
	if hash == "" {
		hash = dummy()
	}
	var m, t uint32
	var p uint8
	var v int
	f := strings.Split(hash, "$")
	if len(f) != 6 || f[1] != "argon2id" {
		return false, ErrBadHash
	}
	if _, err := fmt.Sscanf(f[2], "v=%d", &v); err != nil || v != argon2.Version {
		return false, ErrBadHash
	}
	if _, err := fmt.Sscanf(f[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil ||
		m < 8 || m > maxMemoryKiB || t < 1 || t > maxPasses || p < 1 || p > maxThreads {
		return false, ErrBadHash
	}
	salt, err := base64.RawStdEncoding.DecodeString(f[4])
	if err != nil || len(salt) < 8 {
		return false, ErrBadHash
	}
	want, err := base64.RawStdEncoding.DecodeString(f[5])
	if err != nil || len(want) < 16 || len(want) > maxKeyLen {
		return false, ErrBadHash
	}
	got, err := derive(ctx, password, salt, m, t, p, uint32(len(want)))
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// derive computes one argon2id key, waiting for a free slot or for ctx to end.
func derive(ctx context.Context, password string, salt []byte, m, t uint32, p uint8, n uint32) ([]byte, error) {
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-slots }()
	return argon2.IDKey([]byte(password), salt, t, m, p, n), nil
}

// dummy is a hash of a random password nobody knows, made once.
var dummy = sync.OnceValue(func() string {
	h, err := HashPassword(context.Background(), rand.Text())
	if err != nil {
		panic(err)
	}
	return h
})
