// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
)

// TokenPrefix starts every API token minted now, so a leaked one is easy to recognise and a
// bearer value without a known prefix is refused before any database lookup. LegacyTokenPrefix
// started the ones minted before the Minzo rename; IsAPIToken still accepts them, so a token a
// script already holds keeps working and nobody has to re-issue one on upgrade.
const (
	TokenPrefix       = "mzt_"
	LegacyTokenPrefix = "cit_"
)

// Prefixes of the agent credentials (docs/api/agent-protocol.md). The user API accepts only the
// API token prefixes and the agent API only the registration and secret ones, so neither works on
// the other side. LegacyRegTokenPrefix is the pre-rename registration prefix, still accepted by
// IsRegToken: agents in the field hold those values.
const (
	RegTokenPrefix       = "mz_"
	LegacyRegTokenPrefix = "rt_"
	AgentSecretPrefix    = "cas_"
	AgentAccessPrefix    = "cat_"
	JobTokenPrefix       = "jt_"
)

// IsAPIToken reports whether value carries an API token prefix, new or legacy. Verification goes
// through here, so a caller never has to know there are two.
func IsAPIToken(value string) bool {
	return strings.HasPrefix(value, TokenPrefix) || strings.HasPrefix(value, LegacyTokenPrefix)
}

// IsRegToken reports whether value carries a registration token prefix, new or legacy.
func IsRegToken(value string) bool {
	return strings.HasPrefix(value, RegTokenPrefix) || strings.HasPrefix(value, LegacyRegTokenPrefix)
}

// NewRegToken returns a new registration token value and the hash stored for it.
func NewRegToken() (value string, hash []byte) { return prefixed(RegTokenPrefix) }

// NewAgentSecret returns a new agent secret and the hash stored for it.
func NewAgentSecret() (value string, hash []byte) { return prefixed(AgentSecretPrefix) }

// NewAgentAccess returns a short-lived access credential issued after a signed assertion.
func NewAgentAccess() (value string, hash []byte) { return prefixed(AgentAccessPrefix) }

// NewJobToken returns a new job token and the hash stored for it.
func NewJobToken() (value string, hash []byte) { return prefixed(JobTokenPrefix) }

func prefixed(prefix string) (string, []byte) {
	value := prefix + random32()
	return value, Hash(value)
}

// NewSessionID returns a new session cookie value and the hash stored for it.
func NewSessionID() (value string, hash []byte) {
	value = random32()
	return value, Hash(value)
}

// NewToken returns a new API token value and the hash stored for it.
func NewToken() (value string, hash []byte) { return prefixed(TokenPrefix) }

// OneTimePassword returns a password for a new or reset account; the user must replace it.
func OneTimePassword() string { return rand.Text() }

// Hash returns the SHA-256 of a session id or API token. The values carry 256 random bits, so a
// fast hash is enough: there is nothing to guess.
func Hash(value string) []byte {
	h := sha256.Sum256([]byte(value))
	return h[:]
}

func random32() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
