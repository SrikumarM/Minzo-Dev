// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// me returns the caller's account and, as effective, the scope of each permission they hold
// globally and in each project where they hold a role (plan R12).
func (s *Server) me(c *call) error {
	type effective struct {
		Global   map[rbac.Permission]rbac.Scope            `json:"global"`
		Projects map[string]map[rbac.Permission]rbac.Scope `json:"projects"`
	}
	var e effective
	e.Global, e.Projects = c.p.Effective()
	u, due := toUser(c.p.User), passwordDue(c.caller)
	u.MustChangePassword = &due
	writeJSON(c.w, http.StatusOK, struct {
		userJSON
		Effective effective `json:"effective"`
		// MFAEnrolmentRequired: every route but enrolment answers 403 until a second factor is set up.
		MFAEnrolmentRequired bool `json:"mfaEnrolmentRequired"`
		// SessionVia is how this session began, "password" or "oidc"; empty for an API token.
		SessionVia string `json:"sessionVia,omitempty"`
	}{u, e, mfaDue(c.caller), c.p.User.SessionVia})
	return nil
}

// changePassword replaces the caller's password after checking the current one, ends the
// caller's other sessions and revokes the caller's API tokens (SetPassword), so a token that may
// have leaked with the old password stops working. The caller keeps the session they changed it
// from. Someone who came in through single sign-on and must choose a password (passwordDue) is not asked
// for the current one: the provider has just confirmed who they are, and they may never have seen it.
func (s *Server) changePassword(c *call) error {
	var b struct{ CurrentPassword, NewPassword string }
	if err := decode(c, &b); err != nil {
		return err
	}
	st, err := s.policy(c.ctx())
	if err != nil {
		return err
	}
	if err := checkPassword("newPassword", b.NewPassword, st); err != nil {
		return err
	}
	if b.NewPassword == b.CurrentPassword {
		return badRequest("newPassword must differ from the current password")
	}
	u := c.p.User
	if err := s.limit(c.ctx(), u.ID, u.Username, auth.ClientAddr(c.r, s.proxies), false); err != nil {
		return err
	}
	if !u.LocalLogin {
		return errLocalOff
	}
	current := b.CurrentPassword
	afterSSO := passwordDue(c.caller) && u.SessionVia == "oidc"
	if afterSSO {
		current = b.NewPassword
	}
	ok, err := auth.CheckPassword(c.ctx(), u.PasswordHash, current)
	if err != nil {
		return err
	}
	if afterSSO && ok {
		return badRequest("newPassword must differ from the one-time password")
	}
	if !afterSSO && !ok {
		return forbidden("bad_password", "the current password is wrong")
	}
	hash, err := auth.HashPassword(c.ctx(), b.NewPassword)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := c.hold(tx); err != nil {
			return err
		}
		cur, err := store.UserByID(c.ctx(), tx, u.ID)
		if err != nil {
			return err
		}
		if !cur.LocalLogin { // an administrator turned it off in the meantime
			return errLocalOff
		}
		if err := store.SetPassword(c.ctx(), tx, u.ID, hash, false); err != nil {
			return err
		}
		if err := store.DeleteSessions(c.ctx(), tx, u.ID, c.caller.SessionHash); err != nil {
			return err
		}
		return c.audit(tx, "auth.password_change", "user", strconv.FormatInt(u.ID, 10), nil)
	})
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
