// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"time"
)

// TokenPrefix starts every API token, so a leaked one is easy to recognise and a bearer value
// without it is refused before any database lookup.
const TokenPrefix = "mzt_"

// Prefixes of the agent credentials (docs/api/agent-protocol.md). The user API accepts only the
// API token prefix and the agent API only the registration and secret ones, so neither works on
// the other side.
const (
	RegTokenPrefix    = "mz_"
	AgentSecretPrefix = "mzs_"
	AgentAccessPrefix = "mza_"
	JobTokenPrefix    = "mzj_"
)

// IsAPIToken reports whether value carries the API token prefix.
func IsAPIToken(value string) bool { return strings.HasPrefix(value, TokenPrefix) }

// IsRegToken reports whether value carries the registration token prefix.
func IsRegToken(value string) bool { return strings.HasPrefix(value, RegTokenPrefix) }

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

// SetupTokenTTL is how long the first-run setup token stays usable (ADR 0062). It bounds how long
// a token scraped from a shipped log file is worth anything; an install that sat unclaimed for a
// day mints a new one on its next start.
const SetupTokenTTL = 24 * time.Hour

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
