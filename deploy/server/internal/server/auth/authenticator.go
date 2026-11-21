// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"minzo.dev/minzo/internal/server/store"
)

// CookieName is the session cookie. The __Host- prefix makes browsers accept it only with
// Secure, Path=/ and no Domain, so a sibling host cannot set or read it.
const CookieName = "__Host-ci_session"

// ErrUnauthenticated means the request carries no valid credential.
var ErrUnauthenticated = errors.New("unauthenticated")

// Via says which credential authenticated a request.
type Via int

const (
	ViaSession Via = iota + 1
	ViaToken
)

// Caller is an authenticated request's user and credential.
type Caller struct {
	User        store.User
	Via         Via
	SessionHash []byte // set for ViaSession
	TokenID     int64  // set for ViaToken
}

// Authenticator finds the caller of a request.
type Authenticator struct {
	DB store.DB
	// Idle reports the idle timeout a session is judged by: the sign-in policy's
	// session_idle_minutes, which an administrator changes without a restart (ADR 0057).
	Idle func(context.Context) time.Duration
}

// Authenticate returns the caller of r, ErrUnauthenticated, or a store error. When an
// Authorization header is present it is the only credential judged, even if it is invalid and a
// session cookie is also sent.
func (a *Authenticator) Authenticate(r *http.Request) (Caller, error) {
	if hs := r.Header.Values("Authorization"); len(hs) > 0 {
		scheme, value, ok := strings.Cut(hs[0], " ")
		if len(hs) != 1 || !ok || !strings.EqualFold(scheme, "Bearer") || !IsAPIToken(value) {
			return Caller{}, ErrUnauthenticated
		}
		u, id, err := store.TokenUser(r.Context(), a.DB, Hash(value))
		if err != nil {
			return Caller{}, unauthenticated(err)
		}
		return Caller{User: u, Via: ViaToken, TokenID: id}, nil
	}
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return Caller{}, ErrUnauthenticated
	}
	hash := Hash(c.Value)
	u, err := store.SessionUser(r.Context(), a.DB, hash, a.Idle(r.Context()))
	if err != nil {
		return Caller{}, unauthenticated(err)
	}
	return Caller{User: u, Via: ViaSession, SessionHash: hash}, nil
}

func unauthenticated(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return ErrUnauthenticated
	}
	return err
}
