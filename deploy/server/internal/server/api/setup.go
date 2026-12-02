// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"io/fs"
	"net/http"
	"os"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// setupRoutes declares the first-run setup routes (ADR 0062), which turn the setup token minted at
// start into the install's first global Admin. Each answers 404 while an enabled global Admin
// exists, so on every install past its first minutes they are not there at all; table appends them.
func (s *Server) setupRoutes() []route {
	r := func(method, pattern string, perm rbac.Permission, h func(*call) error) route {
		return route{Route: rbac.Route{Method: method, Pattern: pattern, Perm: perm, Judged: rbac.Global}, h: h}
	}
	return []route{
		r("GET", "/api/setup", rbac.Public, s.setupRequired),
		r("POST", "/api/setup/verify", rbac.Public, s.verifySetup),
		r("POST", "/api/setup", rbac.Public, s.claimSetup),
	}
}

// errBadSetupToken refuses a wrong, expired or claimed setup token, without saying which: the
// routes are open to anyone who can reach the server while the window is open.
var errBadSetupToken = &apiError{status: http.StatusUnauthorized, code: "bad_token",
	msg: "that is not the setup token, or it has expired; read the current one with minzo-server setup-token"}

// setupOpen reports whether the install still has no administrator, as 404 once it has one. Every
// setup handler calls it before it reads a body or counts a rate limit: a set-up install must
// answer 404 and nothing else, and must not record an attempt for every probe.
func (s *Server) setupOpen(ctx context.Context, db store.DB) error {
	n, err := store.CountEnabledGlobalAdmins(ctx, db)
	if err != nil {
		return err
	}
	if n > 0 {
		return notFound("page")
	}
	return nil
}

// setupToken returns the live token row when value is it. Only the hash is stored and the compare
// is constant time, so neither the database nor the timing tells a guesser how close they were.
func (s *Server) setupToken(ctx context.Context, db store.DB, value string) (store.SetupToken, error) {
	t, err := store.LiveSetupToken(ctx, db)
	if errors.Is(err, store.ErrNotFound) {
		return t, errBadSetupToken
	}
	if err != nil {
		return t, err
	}
	if subtle.ConstantTimeCompare(auth.Hash(value), t.Hash) != 1 {
		return t, errBadSetupToken
	}
	return t, nil
}

// limitSetup counts one setup attempt against the client address. There is no username to key on
// yet, so this is the login limiter's address limit alone (R5). The token carries 256 random bits,
// so guessing is not the threat; the limit keeps an unclaimed install from being a free hashing
// oracle.
func (s *Server) limitSetup(c *call) error {
	return s.limit(c.ctx(), 0, "", auth.ClientAddr(c.r, s.proxies), true)
}

// setupRequired lets the sign-in screen offer the setup link, so the operator does not have to
// guess the address. Its 404 is the answer on every install that has been set up.
func (s *Server) setupRequired(c *call) error {
	if err := s.setupOpen(c.ctx(), s.pool); err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"required": true})
	return nil
}

// verifySetup checks the token so step 1 of the screen can fail before the account form is filled
// in. It is not the security boundary: claimSetup carries the token again and checks everything.
func (s *Server) verifySetup(c *call) error {
	if err := s.setupOpen(c.ctx(), s.pool); err != nil {
		return err
	}
	var b struct{ Token string }
	if err := decode(c, &b); err != nil {
		return err
	}
	if err := s.limitSetup(c); err != nil {
		return err
	}
	if _, err := s.setupToken(c.ctx(), s.pool, b.Token); err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// claimSetup makes the first global Admin from the setup token and signs them in.
//
// The claim is one transaction under LockBootstrap, which re-reads both the administrator count and
// the token inside it. That is what makes it safe to leave the routes open with no session of their
// own: two browsers, or a browser racing bootstrap-admin, cannot both win - the second finds an
// administrator and gets the same 404 as the rest of the world.
func (s *Server) claimSetup(c *call) error {
	if err := s.setupOpen(c.ctx(), s.pool); err != nil {
		return err
	}
	var b struct{ Token, Username, Email, DisplayName, Password string }
	if err := decode(c, &b); err != nil {
		return err
	}
	if err := s.limitSetup(c); err != nil {
		return err
	}
	if !auth.UsernameRule.MatchString(b.Username) {
		return badRequest("%s", auth.UsernameHelp)
	}
	if err := checkProfile(b.DisplayName, b.Email); err != nil {
		return err
	}
	st, err := s.policy(c.ctx())
	if err != nil {
		return err
	}
	if err := checkPassword("password", b.Password, st.PasswordMinLength); err != nil {
		return err
	}
	hash, err := auth.HashPassword(c.ctx(), b.Password)
	if err != nil {
		return err
	}
	addr := auth.ClientAddr(c.r, s.proxies)
	value, sessionHash := auth.NewSessionID()
	var u store.User
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.XactLock(c.ctx(), tx, store.LockBootstrap); err != nil {
			return err
		}
		if err := s.setupOpen(c.ctx(), tx); err != nil {
			return err
		}
		t, err := s.setupToken(c.ctx(), tx, b.Token)
		if err != nil {
			return err
		}
		// No one-time password: the operator chose this password themselves, and the change-it-now
		// dance is what this whole route exists to remove.
		u, err = store.CreateUser(c.ctx(), tx, b.Username, b.Email, b.DisplayName, hash, false)
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("username %q is taken", b.Username)
		}
		if err != nil {
			return err
		}
		if _, _, err := store.ReplaceRoles(c.ctx(), tx, u.ID, []store.Assignment{{Role: "admin"}}); err != nil {
			return err
		}
		if err := store.UseSetupToken(c.ctx(), tx, t.ID); err != nil {
			return err
		}
		if err := store.CreateSession(c.ctx(), tx, u.ID, sessionHash); err != nil {
			return err
		}
		// The new administrator is the actor: on this route there is nobody else it could be.
		err = store.Audit(c.ctx(), tx, store.Event{ActorID: u.ID, Action: "auth.setup_admin", TargetType: "user",
			TargetID: itoa(u.ID), Data: map[string]any{"username": u.Username, "email": u.Email, "address": addr}})
		if err != nil {
			return err
		}
		// The roles were written after the insert, so the row read back is the one to answer with.
		u, err = store.UserByID(c.ctx(), tx, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	s.dropSetupToken()
	setCookie(c.w, value)
	writeJSON(c.w, http.StatusOK, map[string]any{"user": toUser(u)})
	return nil
}

// dropSetupToken deletes the token file now the window has shut. The claim is committed, so a
// failure here cannot fail the request: it only leaves a spent secret on disk, which is worth a
// log line and nothing more.
func (s *Server) dropSetupToken() {
	if s.opts.SetupTokenFile == "" {
		return
	}
	if err := os.Remove(s.opts.SetupTokenFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.log.Warn("could not delete the claimed setup token file; delete it by hand", "path", s.opts.SetupTokenFile, "err", err)
	}
}
