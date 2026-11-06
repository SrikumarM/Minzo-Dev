// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// The TOTP parameters (RFC 6238): SHA-1, 6 digits, 30-second steps, one step of drift either way.
// They are the defaults every authenticator app assumes, so the otpauth URI does not name them.
const (
	totpStep   = 30
	totpDigits = 6
	totpSkew   = 1
)

// NewTOTPSecret returns 20 random bytes, the RFC 4226 recommended length for SHA-1.
func NewTOTPSecret() []byte {
	b := make([]byte, 20)
	rand.Read(b)
	return b
}

// Base32 is the secret as an authenticator app takes it typed: base32 without padding.
func Base32(secret []byte) string {
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)
}

// TOTPURI returns the otpauth:// URI an authenticator app scans.
func TOTPURI(issuer, account string, secret []byte) string {
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	return "otpauth://totp/" + label + "?secret=" + Base32(secret) + "&issuer=" + url.QueryEscape(issuer)
}

// totpAt returns the code of secret for time step n.
func totpAt(secret []byte, n int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(n))
	m := hmac.New(sha1.New, secret)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1_000_000)
}

// TOTPCode returns the code of secret at t; tests and the e2e harness use it.
func TOTPCode(secret []byte, t time.Time) string { return totpAt(secret, t.Unix()/totpStep) }

// CheckTOTP returns the time step code matches at now, within one step of drift, or 0. The caller
// must refuse a step at or before the last one it accepted, so a code works once.
func CheckTOTP(secret []byte, code string, now time.Time) int64 {
	code = strings.TrimSpace(code)
	if len(code) != totpDigits {
		return 0
	}
	n := now.Unix() / totpStep
	var found int64
	for i := n - totpSkew; i <= n+totpSkew; i++ {
		// every candidate is compared, so the time taken does not say which step matched
		if subtle.ConstantTimeCompare([]byte(totpAt(secret, i)), []byte(code)) == 1 {
			found = i
		}
	}
	return found
}

// NewRecoveryCodes returns n recovery codes of 80 random bits, formatted xxxx-xxxx-xxxx-xxxx in
// lowercase base32, and their hashes. 80 bits leave nothing to guess, so SHA-256 is enough.
func NewRecoveryCodes(n int) (codes []string, hashes [][]byte) {
	enc := base32.StdEncoding.WithPadding(base32.NoPadding)
	for range n {
		b := make([]byte, 10)
		rand.Read(b)
		s := strings.ToLower(enc.EncodeToString(b)) // 16 characters
		code := s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16]
		codes = append(codes, code)
		hashes = append(hashes, RecoveryHash(code))
	}
	return codes, hashes
}

// RecoveryHash hashes a recovery code as typed: case, spaces and dashes do not matter.
func RecoveryHash(code string) []byte {
	c := strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, strings.ToLower(strings.TrimSpace(code)))
	return Hash("rc:" + c)
}
