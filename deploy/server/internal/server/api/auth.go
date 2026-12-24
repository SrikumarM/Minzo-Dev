// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/store"
)

// login checks a username and password and starts a session.
func (s *Server) login(c *call) error {
	var b struct{ Username, Password string }
	if err := decode(c, &b); err != nil {
		return err
	}
	b.Username = strings.TrimSpace(b.Username) // usernames never hold spaces; a pasted one often does
	if b.Username == "" || len(b.Username) > 256 || b.Password == "" {
		return badRequest("username and password are required")
	}
	addr := auth.ClientAddr(c.r, s.proxies)
	u, err := store.UserByName(c.ctx(), s.pool, b.Username)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if err := s.limit(c.ctx(), u.ID, b.Username, addr, true); err != nil {
		return err
	}
	// Account lockout (rebrand): after lockoutThreshold failed password sign-ins an account is locked
	// for lockoutMinutes. Global Admins are exempt so a known username cannot be
	// used to lock every admin out; lockout is off while lockoutThreshold is 0.
	pol, err := s.policy(c.ctx())
	if err != nil {
		return err
	}
	admin := slices.Contains(u.Roles, globalAdmin)
	locked := false
	if u.ID != 0 && pol.LockoutThreshold > 0 && !admin {
		until, err := store.LockedUntil(c.ctx(), s.pool, u.ID)
		if err != nil {
			return err
		}
		locked = until.After(time.Now())
	}
	// The hash is checked whether or not the account is locked, so a locked account answers in the
	// same time as a wrong password and cannot be used as a timing oracle.
	ok, err := auth.CheckPassword(c.ctx(), u.PasswordHash, b.Password)
	if err != nil {
		return err
	}
	reason := ""
	switch {
	case u.ID == 0:
		reason = "unknown_user"
	case !u.LocalLogin:
		reason = "local_off"
	case locked:
		reason = "locked"
	case !ok:
		reason = "bad_password"
	case u.Disabled:
		reason = "disabled"
	}
	if reason != "" {
		// A wrong password counts toward lockout; no other reason does.
		if reason == "bad_password" && pol.LockoutThreshold > 0 && !admin {
			if err := store.RecordLoginFailure(c.ctx(), s.pool, u.ID, pol.LockoutThreshold, pol.LockoutMinutes); err != nil {
				return err
			}
		}
		// The submitted name of an unknown user is not stored: people sometimes type their
		// password into the username field. Every reason gets the same error as a wrong password,
		// so the response does not name an account that has one; only the audit row tells them
		// apart. An account with single sign-on only is the exception, by choice: it is told where
		// to sign in, which shows that the name exists.
		ev := store.Event{ActorID: u.ID, Action: "auth.login_failed", Data: map[string]any{"reason": reason, "address": addr}}
		if u.ID != 0 {
			ev.TargetType, ev.TargetID = "user", strconv.FormatInt(u.ID, 10)
		}
		if err := store.Audit(c.ctx(), s.pool, ev); err != nil {
			return err
		}
		if reason == "local_off" {
			return errSSOOnly
		}
		return errBadLogin
	}
	// A correct password clears the lockout counters, including for an MFA user who still has the code
	// step ahead: the password step is what lockout counts.
	if err := store.ClearLoginFailures(c.ctx(), s.pool, u.ID); err != nil {
		return err
	}
	// Only someone who typed the right password gets this answer.
	if u.OTPExpired() {
		ev := store.Event{ActorID: u.ID, Action: "auth.login_failed", TargetType: "user", TargetID: strconv.FormatInt(u.ID, 10),
			Data: map[string]any{"reason": "otp_expired", "address": addr}}
		if err := store.Audit(c.ctx(), s.pool, ev); err != nil {
			return err
		}
		return errOTPExpired
	}
	// A confirmed second factor: no session yet, only a short-lived token for the code step.
	if u.MFAEnabled {
		writeJSON(c.w, http.StatusOK, map[string]any{"mfaRequired": true, "mfaToken": s.sealPending(u)})
		return nil
	}
	value, hash := auth.NewSessionID()
	err = s.tx(c, func(tx pgx.Tx) error {
		// A disable or reset that committed after the password check wins.
		cur, err := store.LockUser(c.ctx(), tx, u.ID)
		if err != nil {
			return err
		}
		if cur.Disabled || cur.PasswordHash != u.PasswordHash {
			return errBadLogin
		}
		if err := store.CreateSession(c.ctx(), tx, u.ID, hash); err != nil {
			return err
		}
		return store.Audit(c.ctx(), tx, store.Event{ActorID: u.ID, Action: "auth.login", TargetType: "user",
			TargetID: strconv.FormatInt(u.ID, 10), Data: map[string]any{"address": addr}})
	})
	if err != nil {
		return err
	}
	setCookie(c.w, value)
	writeJSON(c.w, http.StatusOK, map[string]any{"user": toUser(u)})
	return nil
}

// loginKey folds a submitted username to lower case and returns a keyed MAC of it as hex, so the
// rate-limit key groups a user's attempts without storing the submitted text. The MAC is keyed by
// the master key: people sometimes type their password into the username field, and a bare hash
// would let a reader of login_attempts (or an in-hour backup) brute-force it offline (F25).
func (s *Server) loginKey(username string) string {
	return hex.EncodeToString(s.opts.Sealer.MAC("login.ratelimit", []byte(strings.ToLower(username))))
}

// limit counts one attempt from addr for the user named username (userID 0 when no such user
// exists) and refuses it once a login limit is passed. The keys are counted widest first and
// counting stops at the first key over its limit, so a refused attempt never counts against the
// username: one address adds at most 5 a minute to a user's count and cannot lock that user out.
// The address key is skipped for password changes, which count against the username limits only.
func (s *Server) limit(ctx context.Context, userID int64, username, addr string, withAddr bool) error {
	st, err := s.policy(ctx)
	if err != nil {
		return err
	}
	// The username keys hold a hash of the name, never the name itself: people sometimes type their
	// password into the username field, and the raw key would then sit in login_attempts in clear
	// for anyone with database or in-hour-backup access to read (F6). The hash still groups a user's
	// attempts the same way, so the limit is unchanged; the address key carries no user input.
	name, from := s.loginKey(username), limitAddr(addr)
	keys := []struct {
		kind, key string
		max       int
	}{
		{"address", "a:" + from, st.LoginLimitAddress},
		{"user_address", "ua:" + name + "|" + from, st.LoginLimitUserAddress},
		{"user", "u:" + name, st.LoginLimitUser},
	}
	for _, k := range keys {
		if k.kind == "address" && !withAddr {
			continue
		}
		// No user to count against: the first-run setup routes have no username to send (R5). One
		// shared key for them all would let a few addresses lock the setup window for everyone.
		if k.kind != "address" && username == "" {
			continue
		}
		n, err := store.RecordAttempt(ctx, s.pool, k.key)
		if err != nil {
			return err
		}
		if n <= k.max {
			continue
		}
		if n == k.max+1 { // audited once per limit and window
			// The submitted name is not stored: people sometimes type their password into the
			// username field. A real user is recorded by id.
			ev := store.Event{Action: "auth.rate_limited", Data: map[string]any{"limit": k.kind, "address": addr}}
			if userID != 0 {
				ev.TargetType, ev.TargetID = "user", strconv.FormatInt(userID, 10)
			}
			if err := store.Audit(ctx, s.pool, ev); err != nil {
				return err
			}
		}
		return errRateLimited
	}
	return nil
}

// limitAddr is the address a login limit counts against: the client address, or its /64 for
// IPv6, because one host commonly holds a whole /64 and could otherwise rotate addresses.
func limitAddr(addr string) string {
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return addr
	}
	if a = a.Unmap(); a.Is6() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return a.String()
}

// logout ends the caller's session.
func (s *Server) logout(c *call) error {
	err := s.tx(c, func(tx pgx.Tx) error {
		if err := store.DeleteSession(c.ctx(), tx, c.caller.SessionHash); err != nil {
			return err
		}
		return c.audit(tx, "auth.logout", "user", strconv.FormatInt(c.p.User.ID, 10), nil)
	})
	if err != nil {
		return err
	}
	clearCookie(c.w)
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
