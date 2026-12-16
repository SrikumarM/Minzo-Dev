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

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/store"
)

// The sealing purposes of the second factor (ADR 0048).
const (
	mfaSecretPurpose  = "mfa.totp"
	mfaPendingPurpose = "mfa.pending"
	mfaIssuer         = "Minzo Dev"
	mfaPendingTTL     = 5 * time.Minute
	// mfaFailLimit is how many wrong 6-digit codes in a row lock the second factor on the sign-in
	// path; the lock then grows by 2^(n-mfaFailLimit) minutes, capped at mfaLockCapMinutes, so a run
	// of guesses slows to one try a day while the per-minute login limit handles short bursts. Only
	// the 6-digit code is locked: recovery codes are 80-bit and stay a way in, and a resync needs two
	// valid codes. shortcut: fixed here, not a Policy setting; make them settings if an operator ever
	// needs to tune the lockout.
	mfaFailLimit      = 5
	mfaLockCapMinutes = 24 * 60
)

var (
	errMFADue = &apiError{status: http.StatusForbidden, code: "mfa_enrolment_required",
		msg: "set up a second sign-in factor on My account first", reason: "mfa_enrolment_required"}
	// errMFATokenBlocked refuses an API token of an account that must still enrol a second factor.
	// Enrolment happens in a browser, so a token cannot clear it; without this an administrator who
	// turns require_mfa on would lock every browser session to enrolment while the account's existing
	// tokens kept full access until their own expiry - up to a year - which is not the gate the
	// administrator believes they switched on.
	errMFATokenBlocked = &apiError{status: http.StatusForbidden, code: "mfa_enrolment_required",
		msg: "this account must set up two-step sign-in in a browser; its API tokens do not work until it does", reason: "mfa_enrolment_required_token"}
	errBadCode = &apiError{status: http.StatusUnauthorized, code: "unauthorized", msg: "wrong or used code"}
	// errWrongCode is errBadCode for a signed-in caller: a 401 would end the session (fail clears
	// the cookie and the web app goes to the sign-in page), so a typo would sign the caller out.
	errWrongCode = &apiError{status: http.StatusBadRequest, code: "bad_code", msg: "wrong or used code"}
)

// passwordDue reports whether the caller must choose a password before anything else: in a session of
// a user whose password is a one-time password. Once that has expired it opens nothing, so someone who
// came in through single sign-on goes straight in (ADR 0070).
func passwordDue(c auth.Caller) bool {
	u := c.User
	return u.MustChangePassword && c.Via == auth.ViaSession && !(u.SessionVia == "oidc" && u.OTPExpired())
}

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

// mfaLogin finishes a password sign-in with a TOTP code or a recovery code, or, given two
// consecutive codes (code and code2), resyncs a drifted device clock and signs in (ADR 0051).
func (s *Server) mfaLogin(c *call) error {
	var b struct{ Token, Code, Code2 string }
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.Token == "" || b.Code == "" || len(b.Code) > 64 || len(b.Code2) > 64 {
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
	target := strconv.FormatInt(u.ID, 10)
	var via string
	var ok bool
	if b.Code2 != "" {
		via = "resync"
		_, ok, err = s.resyncTOTP(c, s.pool, u.ID, b.Code, b.Code2)
	} else {
		// A 6-digit code is a guess at the TOTP, so it counts toward the per-user lockout; a run of
		// wrong codes locks the factor for a growing time even across addresses, which the per-minute
		// limit above does not. A recovery code (not six digits) is 80-bit and is neither counted nor
		// blocked, so the owner always keeps a way in (F7).
		if len(strings.TrimSpace(b.Code)) == 6 {
			blocked, lerr := store.MFAAttempt(c.ctx(), s.pool, u.ID, mfaFailLimit, mfaLockCapMinutes)
			if lerr != nil {
				return lerr
			}
			if blocked {
				if err := store.Audit(c.ctx(), s.pool, store.Event{ActorID: u.ID, Action: "auth.mfa_failed", TargetType: "user",
					TargetID: target, Data: map[string]any{"address": addr, "locked": true}}); err != nil {
					return err
				}
				return errRateLimited
			}
		}
		via, ok, err = s.checkSecondFactor(c, u.ID, b.Code)
	}
	if err != nil {
		return err
	}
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
		step := auth.CheckTOTP(secret, code, time.Now(), m.Offset)
		if step == 0 {
			return "", false, nil
		}
		ok, err := store.UseStep(c.ctx(), s.pool, userID, step)
		return "totp", ok, err
	}
	ok, err := store.UseRecoveryCode(c.ctx(), s.pool, userID, auth.RecoveryHash(code))
	return "recovery_code", ok, err
}

// mfaUsers lists every user's two-step sign-in status for the MFA tab of Organization preferences
// (rebrand). It carries its own permission, mfa.view, split off users.view so a role can administer
// two-step sign-in without seeing or editing the user directory. Unlike GET /api/users it always
// includes the enrolment time and recovery-code count, because mfa.view is itself the administrative
// permission that endpoint withholds that map behind (F5); and it lists everyone, never owner-scoped.
func (s *Server) mfaUsers(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	us, err := store.ListUsers(c.ctx(), s.pool, nil, after, limit)
	if err != nil {
		return err
	}
	ids := make([]int64, len(us))
	for i, u := range us {
		ids[i] = u.ID
	}
	mfa, err := store.ListMFAStatus(c.ctx(), s.pool, ids)
	if err != nil {
		return err
	}
	items := make([]userJSON, len(us))
	zero := 0
	for i, u := range us {
		items[i] = toUser(u)
		if m, ok := mfa[u.ID]; ok {
			left := m.RecoveryLeft
			items[i].MFAEnrolledAt, items[i].RecoveryCodesLeft = optTS(m.EnrolledAt), &left
		} else {
			// Not enrolled shows as "Off" with zero codes, never a blank the column would mistake for
			// unknown.
			items[i].RecoveryCodesLeft = &zero
		}
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(u userJSON) int64 { return u.ID }))
	return nil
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
		"recoveryCodesLeft": left, "hasPassword": c.p.User.LocalLogin})
	return nil
}

// startMFA makes a new secret for the caller and answers it for the authenticator app. It is not
// in force until confirmMFA.
func (s *Server) startMFA(c *call) error {
	u := c.p.User
	if !u.LocalLogin {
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
	step := auth.CheckTOTP(secret, b.Code, time.Now(), 0) // StartMFA cleared any offset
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
		return errWrongCode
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

// errOwnMFA refuses the admin paths on the caller's own factor: they skip the password and code
// the My account paths ask for, so a stolen admin session could otherwise drop the factor.
var errOwnMFA = refusal(http.StatusConflict, "own_account", "manage your own second factor on My account")

// resetMFA removes a user's second factor, for a user who lost the device and the recovery codes,
// and ends the user's sessions. Like a password reset it takes over the account, so it needs the
// same guards.
func (s *Server) resetMFA(c *call) error {
	u, err := s.pathUser(c)
	if err != nil {
		return err
	}
	if u.ID == c.p.User.ID {
		return errOwnMFA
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
		if err := store.DeleteSessions(c.ctx(), tx, u.ID, nil); err != nil {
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

// resyncTOTP measures the drift of user's device from two consecutive codes and stores it; codes
// at or before the last accepted step are refused. It answers the offset found.
func (s *Server) resyncTOTP(c *call, db store.DB, userID int64, code1, code2 string) (int64, bool, error) {
	m, err := store.GetMFA(c.ctx(), db, userID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !m.Confirmed) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	secret, err := s.opts.Sealer.Open(mfaSecretPurpose, m.Secret)
	if err != nil {
		return 0, false, err
	}
	off, first, second, ok := auth.ResyncTOTP(secret, code1, code2, time.Now())
	if !ok {
		return 0, false, nil
	}
	ok, err = store.ResyncMFA(c.ctx(), db, userID, off, first, second)
	return off, ok, err
}

// resyncBody is two consecutive codes of the authenticator app.
type resyncBody struct{ Code1, Code2 string }

func (b resyncBody) check() error {
	if b.Code1 == "" || b.Code2 == "" || len(b.Code1) > 64 || len(b.Code2) > 64 {
		return badRequest("code1 and code2 are required")
	}
	return nil
}

// resyncMyMFA resyncs the caller's device clock from two consecutive codes.
func (s *Server) resyncMyMFA(c *call) error {
	var b resyncBody
	if err := decode(c, &b); err != nil {
		return err
	}
	if err := b.check(); err != nil {
		return err
	}
	u := c.p.User
	if err := s.limit(c.ctx(), u.ID, u.Username, auth.ClientAddr(c.r, s.proxies), false); err != nil {
		return err
	}
	err := s.tx(c, func(tx pgx.Tx) error {
		if err := c.hold(tx); err != nil {
			return err
		}
		off, ok, err := s.resyncTOTP(c, tx, u.ID, b.Code1, b.Code2)
		if err != nil {
			return err
		}
		if !ok {
			return errWrongCode
		}
		return c.audit(tx, "user.mfa_resync", "user", strconv.FormatInt(u.ID, 10), map[string]any{"offsetSteps": off})
	})
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

// resetMyMFA removes the caller's second factor, for a lost or replaced device. It needs the
// password and a current code or an unused recovery code, and ends the caller's other sessions.
// Unlike disableMFA it is allowed while the setting requires a factor; the caller must then set
// one up again before anything else.
func (s *Server) resetMyMFA(c *call) error {
	var b struct{ Password, Code string }
	if err := decode(c, &b); err != nil {
		return err
	}
	if b.Password == "" || b.Code == "" || len(b.Code) > 64 {
		return badRequest("password and code are required")
	}
	u := c.p.User
	if !u.LocalLogin {
		return refusal(http.StatusConflict, "sso_account", "this account signs in through single sign-on, whose provider asks for the second factor")
	}
	if err := s.limit(c.ctx(), u.ID, u.Username, auth.ClientAddr(c.r, s.proxies), false); err != nil {
		return err
	}
	// the password first, so a wrong one does not spend the code
	ok, err := auth.CheckPassword(c.ctx(), u.PasswordHash, b.Password)
	if err != nil {
		return err
	}
	if !ok {
		return forbidden("bad_password", "the current password is wrong")
	}
	_, ok, err = s.checkSecondFactor(c, u.ID, b.Code)
	if err != nil {
		return err
	}
	if !ok {
		return errWrongCode
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := c.hold(tx); err != nil {
			return err
		}
		if err := store.DeleteMFA(c.ctx(), tx, u.ID); err != nil {
			return err
		}
		if err := store.DeleteSessions(c.ctx(), tx, u.ID, c.caller.SessionHash); err != nil {
			return err
		}
		return c.audit(tx, "user.mfa_self_reset", "user", strconv.FormatInt(u.ID, 10), nil)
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

// adminResyncMFA resyncs a user's device clock from two consecutive codes the user reads out. It
// changes no credential, but it acts on the user's factor, so it shares the reset's guards.
func (s *Server) adminResyncMFA(c *call) error {
	var b resyncBody
	if err := decode(c, &b); err != nil {
		return err
	}
	if err := b.check(); err != nil {
		return err
	}
	u, err := s.pathUser(c)
	if err != nil {
		return err
	}
	if u.ID == c.p.User.ID {
		return errOwnMFA
	}
	guards := func(tx pgx.Tx) error {
		if err := c.hold(tx); err != nil {
			return err
		}
		if u, err = store.LockUser(c.ctx(), tx, u.ID); err != nil {
			return err
		}
		if err := s.coversRoles(c, u.Roles); err != nil {
			return err
		}
		return approverRole(c, tx, u.Roles)
	}
	// the guards run before the limit, so a caller who may not act on the user cannot use up the
	// user's attempts; every attempt that passes them counts, so the route is no faster way to guess
	if err := s.tx(c, guards); err != nil {
		return err
	}
	if err := s.limit(c.ctx(), u.ID, u.Username, auth.ClientAddr(c.r, s.proxies), false); err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := guards(tx); err != nil {
			return err
		}
		off, ok, err := s.resyncTOTP(c, tx, u.ID, b.Code1, b.Code2)
		if err != nil {
			return err
		}
		if !ok {
			return errWrongCode
		}
		return c.audit(tx, "user.mfa_resync", "user", strconv.FormatInt(u.ID, 10), map[string]any{"offsetSteps": off})
	})
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
