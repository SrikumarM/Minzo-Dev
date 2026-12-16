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
	u := toUser(c.p.User)
	u.MustChangePassword = passwordDue(c.caller)
	writeJSON(c.w, http.StatusOK, struct {
		userJSON
		Effective effective `json:"effective"`
		// MFAEnrolmentRequired: every route but enrolment answers 403 until a second factor is set up.
		MFAEnrolmentRequired bool `json:"mfaEnrolmentRequired"`
	}{u, e, mfaDue(c.caller)})
	return nil
}

// passwordDue reports whether the caller must replace a one-time password before anything else:
// only a session that started with that password. A person who came through single sign-on never
// used it, and an API token outlives no reset (SetPassword), so it was made by such a person.
func passwordDue(c auth.Caller) bool {
	return c.User.MustChangePassword && c.Via == auth.ViaSession && c.User.SessionVia != "oidc"
}

// changePassword replaces the caller's password after checking the current one, ends the
// caller's other sessions and revokes the caller's API tokens (SetPassword), so a token that may
// have leaked with the old password stops working. The caller keeps the session they changed it
// from.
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
	ok, err := auth.CheckPassword(c.ctx(), u.PasswordHash, b.CurrentPassword)
	if err != nil {
		return err
	}
	if !ok {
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
