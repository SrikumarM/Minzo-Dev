// SPDX-License-Identifier: Apache-2.0

package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// The sealing purposes of the second factor (ADR 0048).
const (
	mfaSecretPurpose  = "mfa.totp"
	mfaPendingPurpose = "mfa.pending"
	mfaIssuer         = "AgentHall"
	mfaPendingTTL     = 5 * time.Minute
)

var (
	errMFADue = &apiError{status: http.StatusForbidden, code: "mfa_enrolment_required",
		msg: "set up a second sign-in factor on My account first", reason: "mfa_enrolment_required"}
	errBadCode = &apiError{status: http.StatusUnauthorized, code: "unauthorized", msg: "wrong or used code"}
)

// mfaDue reports whether the caller must enrol a second factor before anything else: the setting
// is on, the session started with a password, and the user has no confirmed factor.
func mfaDue(c auth.Caller) bool {
	u := c.User
	return u.RequireMFA && !u.MFAEnabled && c.Via == auth.ViaSession && u.SessionVia != "oidc"
}

// pendingMFA is what the pending token seals: the user, a fingerprint of the password hash (a
// reset or password change in between voids the token) and the expiry.
type pendingMFA struct {
	User    int64  `json:"u"`
	Pass    []byte `json:"f"`
	Expires int64  `json:"e"`
}

func passFingerprint(hash string) []byte {
	s := sha256.Sum256([]byte(hash))
	return s[:16]
}

func (s *Server) sealPending(u store.User) string {
	b, _ := json.Marshal(pendingMFA{User: u.ID, Pass: passFingerprint(u.PasswordHash), Expires: time.Now().Add(mfaPendingTTL).Unix()})
	return b64url(s.opts.Sealer.Seal(mfaPendingPurpose, b))
}

// mfaLogin finishes a password sign-in with a TOTP code or a recovery code.
func (s *Server) mfaLogin(c *call) error {
	var b struct{ Token, Code string }
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.Token == "" || b.Code == "" || len(b.Code) > 64 {
		return badRequest("token and code are required")
	}
	raw, err := unb64url(b.Token)
	var p pendingMFA
	if err == nil {
		raw, err = s.opts.Sealer.Open(mfaPendingPurpose, raw)
	}
	if err == nil {
		err = json.Unmarshal(raw, &p)
	}
	if err != nil || time.Now().Unix() > p.Expires {
		return &apiError{status: http.StatusUnauthorized, code: "mfa_expired", msg: "the sign-in has expired; enter your password again"}
	}
	u, err := store.UserByID(c.ctx(), s.pool, p.User)
	if err != nil {
		return err
	}
	addr := auth.ClientAddr(c.r, s.proxies)
	// Every code counts against the same limits as a password.
	if err := s.limit(c.ctx(), u.ID, u.Username, addr, true); err != nil {
		return err
	}
	if u.Disabled || subtle.ConstantTimeCompare(passFingerprint(u.PasswordHash), p.Pass) != 1 {
		return &apiError{status: http.StatusUnauthorized, code: "mfa_expired", msg: "the sign-in has expired; enter your password again"}
	}
	via, ok, err := s.checkSecondFactor(c, u.ID, b.Code)
	if err != nil {
		return err
	}
	target := strconv.FormatInt(u.ID, 10)
	if !ok {
		if err := store.Audit(c.ctx(), s.pool, store.Event{ActorID: u.ID, Action: "auth.mfa_failed", TargetType: "user", TargetID: target,
			Data: map[string]any{"address": addr}}); err != nil {
			return err
		}
		return errBadCode
	}
	value, hash := auth.NewSessionID()
	err = s.tx(c, func(tx pgx.Tx) error {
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
		return store.Audit(c.ctx(), tx, store.Event{ActorID: u.ID, Action: "auth.login", TargetType: "user", TargetID: target,
			Data: map[string]any{"address": addr, "mfa": via}})
	})
	if err != nil {
		return err
	}
	setCookie(c.w, value)
	u.MFAEnabled = true
	writeJSON(c.w, http.StatusOK, map[string]any{"user": toUser(u)})
	return nil
}

// checkSecondFactor spends a TOTP code (6 digits) or a recovery code of user and says which.
func (s *Server) checkSecondFactor(c *call, userID int64, code string) (string, bool, error) {
	m, err := store.GetMFA(c.ctx(), s.pool, userID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !m.Confirmed) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	code = strings.TrimSpace(code)
	if len(code) == 6 {
		secret, err := s.opts.Sealer.Open(mfaSecretPurpose, m.Secret)
		if err != nil {
			return "", false, err
		}
		step := auth.CheckTOTP(secret, code, time.Now())
		if step == 0 {
			return "", false, nil
		}
		ok, err := store.UseStep(c.ctx(), s.pool, userID, step)
		return "totp", ok, err
	}
	ok, err := store.UseRecoveryCode(c.ctx(), s.pool, userID, auth.RecoveryHash(code))
	return "recovery_code", ok, err
}

// myMFA reports the caller's second factor.
func (s *Server) myMFA(c *call) error {
	m, err := store.GetMFA(c.ctx(), s.pool, c.p.User.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	left := 0
	if m.Confirmed {
		if left, err = store.RecoveryCodesLeft(c.ctx(), s.pool, c.p.User.ID); err != nil {
			return err
		}
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"enabled": m.Confirmed, "required": c.p.User.RequireMFA,
		"recoveryCodesLeft": left, "hasPassword": c.p.User.PasswordHash != ""})
	return nil
}

// startMFA makes a new secret for the caller and answers it for the authenticator app. It is not
// in force until confirmMFA.
func (s *Server) startMFA(c *call) error {
	u := c.p.User
	if u.PasswordHash == "" {
		return refusal(http.StatusConflict, "sso_account", "this account signs in through single sign-on, whose provider asks for the second factor")
	}
	secret := auth.NewTOTPSecret()
	err := store.StartMFA(c.ctx(), s.pool, u.ID, s.opts.Sealer.Seal(mfaSecretPurpose, secret))
	if errors.Is(err, store.ErrConflict) {
		return conflictErr("a second factor is already set up; turn it off first")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"secret": auth.Base32(secret), "uri": auth.TOTPURI(mfaIssuer, u.Username, secret)})
	return nil
}

// confirmMFA turns the second factor on once a first code checks, and answers ten recovery codes,
// shown once.
func (s *Server) confirmMFA(c *call) error {
	var b struct{ Code string }
	if err := decode(c, &b); err != nil {
		return err
	}
	u := c.p.User
	m, err := store.GetMFA(c.ctx(), s.pool, u.ID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && m.Confirmed) {
		return conflictErr("start the set-up first")
	}
	if err != nil {
		return err
	}
	secret, err := s.opts.Sealer.Open(mfaSecretPurpose, m.Secret)
	if err != nil {
		return err
	}
	step := auth.CheckTOTP(secret, b.Code, time.Now())
	if step == 0 {
		return badRequest("the code does not match; check the device clock and type the code shown now")
	}
	// shortcut: a new set of recovery codes needs turning the factor off and on; add a regenerate
	// route when users run low often (TD-279)
	codes, hashes := auth.NewRecoveryCodes(10)
	err = s.tx(c, func(tx pgx.Tx) error {
		if _, err := store.UseStep(c.ctx(), tx, u.ID, step); err != nil {
			return err
		}
		if err := store.ConfirmMFA(c.ctx(), tx, u.ID, hashes); err != nil {
			return err
		}
		return c.audit(tx, "user.mfa_enrol", "user", strconv.FormatInt(u.ID, 10), nil)
	})
	if errors.Is(err, store.ErrNotFound) {
		return conflictErr("start the set-up first")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"recoveryCodes": codes})
	return nil
}

// disableMFA turns the caller's second factor off; it needs a current code or a recovery code,
// and is refused while the setting requires one.
func (s *Server) disableMFA(c *call) error {
	var b struct{ Code string }
	if err := decode(c, &b); err != nil {
		return err
	}
	u := c.p.User
	if u.RequireMFA {
		return refusal(http.StatusConflict, "mfa_required", "an administrator requires a second factor for local accounts")
	}
	if err := s.limit(c.ctx(), u.ID, u.Username, auth.ClientAddr(c.r, s.proxies), false); err != nil {
		return err
	}
	_, ok, err := s.checkSecondFactor(c, u.ID, b.Code)
	if err != nil {
		return err
	}
	if !ok {
		return errBadCode
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.DeleteMFA(c.ctx(), tx, u.ID); err != nil {
			return err
		}
		return c.audit(tx, "user.mfa_disable", "user", strconv.FormatInt(u.ID, 10), nil)
	})
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// resetMFA removes a user's second factor, for a user who lost the device and the recovery codes.
// Like a password reset it takes over the account, so it needs the same guards.
func (s *Server) resetMFA(c *call) error {
	u, err := s.pathUser(c)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if u, err = store.LockUser(c.ctx(), tx, u.ID); err != nil {
			return err
		}
		if err := s.coversRoles(c, u.Roles); err != nil {
			return err
		}
		if err := approverRole(c, tx, u.Roles); err != nil {
			return err
		}
		if err := store.DeleteMFA(c.ctx(), tx, u.ID); err != nil {
			return err
		}
		return c.audit(tx, "user.mfa_reset", "user", strconv.FormatInt(u.ID, 10), nil)
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("second factor")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
