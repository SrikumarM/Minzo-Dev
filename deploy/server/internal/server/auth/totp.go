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
	// ResyncWindow is how far, in steps either way, a resync looks for a drifted device clock:
	// 20 steps of 30 seconds is 10 minutes. The user_mfa.offset_steps check holds the same bound.
	ResyncWindow = 20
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

// CheckTOTP returns the time step code matches at now shifted by offset steps (the device's drift
// a resync measured), within one step of drift, or 0. The caller must refuse a step at or before
// the last one it accepted, so a code works once.
func CheckTOTP(secret []byte, code string, now time.Time, offset int64) int64 {
	code = strings.TrimSpace(code)
	if len(code) != totpDigits {
		return 0
	}
	n := now.Unix()/totpStep + offset
	var found int64
	for i := n - totpSkew; i <= n+totpSkew; i++ {
		// every candidate is compared, so the time taken does not say which step matched
		if subtle.ConstantTimeCompare([]byte(totpAt(secret, i)), []byte(code)) == 1 {
			found = i
		}
	}
	return found
}

// ResyncTOTP finds the device's drift from two consecutive codes, code2 being the one the device
// shows now: the step offset, within ResyncWindow of now, of code2's step, where code1 matches the
// step before. It returns the offset and the steps of both codes; ok is false when no offset fits,
// or more than one does. The caller must refuse first at or before the last accepted step, so used
// codes cannot resync.
func ResyncTOTP(secret []byte, code1, code2 string, now time.Time) (offset, first, second int64, ok bool) {
	code1, code2 = strings.TrimSpace(code1), strings.TrimSpace(code2)
	if len(code1) != totpDigits || len(code2) != totpDigits {
		return 0, 0, 0, false
	}
	n := now.Unix() / totpStep
	matches := 0
	for d := int64(-ResyncWindow); d <= ResyncWindow; d++ {
		// every candidate is compared, so the time taken does not say which offset matched
		a := subtle.ConstantTimeCompare([]byte(totpAt(secret, n+d-1)), []byte(code1))
		b := subtle.ConstantTimeCompare([]byte(totpAt(secret, n+d)), []byte(code2))
		if a&b == 1 {
			matches++
			offset, first, second = d, n+d-1, n+d
		}
	}
	// a second fit is all but impossible (two 6-digit matches), but an ambiguous drift is refused
	if matches != 1 {
		return 0, 0, 0, false
	}
	return offset, first, second, true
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
