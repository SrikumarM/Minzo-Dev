// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

func (s *Server) users(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	us, err := store.ListUsers(c.ctx(), s.pool, after, limit)
	if err != nil {
		return err
	}
	items := make([]userJSON, len(us))
	for i, u := range us {
		items[i] = toUser(u)
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(u userJSON) int64 { return u.ID }))
	return nil
}

// pathUser loads the user named by the {id} path value.
func (s *Server) pathUser(c *call) (store.User, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.User{}, notFound("user")
	}
	u, err := store.UserByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return u, notFound("user")
	}
	return u, err
}

func (s *Server) user(c *call) error {
	u, err := s.pathUser(c)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toUser(u))
	return nil
}

// assignments checks a requested role list: known roles, valid project names, and at most one
// role per scope.
func (s *Server) assignments(in []roleJSON) ([]store.Assignment, error) {
	out := []store.Assignment{}
	seen := map[string]bool{}
	for _, r := range in {
		if !s.m.Known(r.Role) {
			return nil, badRequest("unknown role %q", r.Role)
		}
		a := store.Assignment{Role: r.Role}
		if r.Project != nil {
			if !projectRule.MatchString(*r.Project) {
				return nil, badRequest("invalid project name %q", *r.Project)
			}
			a.Project = *r.Project
		}
		if seen[a.Project] {
			return nil, badRequest("more than one role for the same scope")
		}
		seen[a.Project] = true
		out = append(out, a)
	}
	return out, nil
}

// replaceRoles applies want and writes one role.assign or role.revoke row per change.
func (c *call) replaceRoles(tx pgx.Tx, userID int64, want []store.Assignment) error {
	added, removed, err := store.ReplaceRoles(c.ctx(), tx, userID, want)
	if errors.Is(err, store.ErrNotFound) {
		return badRequest("%v", err)
	}
	if err != nil {
		return err
	}
	id := strconv.FormatInt(userID, 10)
	for _, a := range removed {
		if err := c.audit(tx, "role.revoke", "user", id, map[string]any{"role": toRole(a).Role, "project": toRole(a).Project}); err != nil {
			return err
		}
	}
	for _, a := range added {
		if err := c.audit(tx, "role.assign", "user", id, map[string]any{"role": toRole(a).Role, "project": toRole(a).Project}); err != nil {
			return err
		}
	}
	return nil
}

// createUser creates an account with a one-time password, returned once.
func (s *Server) createUser(c *call) error {
	var b struct {
		Username, Email, DisplayName string
		Roles                        []roleJSON
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	if !usernameRule.MatchString(b.Username) {
		return badRequest("username must be 1 to 64 characters from A-Z, a-z, 0-9, '.', '_' and '-'")
	}
	if err := checkProfile(b.DisplayName, b.Email); err != nil {
		return err
	}
	roles, err := s.assignments(b.Roles)
	if err != nil {
		return err
	}
	otp := auth.OneTimePassword()
	hash, err := auth.HashPassword(c.ctx(), otp)
	if err != nil {
		return err
	}
	var u store.User
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		u, err = store.CreateUser(c.ctx(), tx, b.Username, b.Email, b.DisplayName, hash, true)
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("username %q is taken", b.Username)
		}
		if err != nil {
			return err
		}
		err = c.audit(tx, "user.create", "user", strconv.FormatInt(u.ID, 10),
			map[string]any{"username": u.Username, "email": u.Email, "displayName": u.DisplayName})
		if err != nil {
			return err
		}
		if err := c.replaceRoles(tx, u.ID, roles); err != nil {
			return err
		}
		u, err = store.UserByID(c.ctx(), tx, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusCreated, map[string]any{"user": toUser(u), "oneTimePassword": otp})
	return nil
}

// updateUser changes a user's profile, enabled state and roles. Absent fields stay as they are;
// "roles": [] removes every role.
func (s *Server) updateUser(c *call) error {
	var b struct {
		DisplayName, Email *string
		Disabled           *bool
		Roles              *[]roleJSON
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	var roles []store.Assignment
	if b.Roles != nil {
		var err error
		if roles, err = s.assignments(*b.Roles); err != nil {
			return err
		}
	}
	id, err := pathID(c, "id")
	if err != nil {
		return notFound("user")
	}
	var u store.User
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		if u, err = store.UserByID(c.ctx(), tx, id); err != nil {
			return err
		}
		target := strconv.FormatInt(u.ID, 10)
		changed := map[string]any{}
		name, email := u.DisplayName, u.Email
		if b.DisplayName != nil && *b.DisplayName != name {
			name, changed["displayName"] = *b.DisplayName, *b.DisplayName
		}
		if b.Email != nil && *b.Email != email {
			email, changed["email"] = *b.Email, *b.Email
		}
		if len(changed) > 0 {
			if err := checkProfile(name, email); err != nil {
				return err
			}
			if err := store.UpdateProfile(c.ctx(), tx, u.ID, name, email); err != nil {
				return err
			}
			if err := c.audit(tx, "user.update", "user", target, changed); err != nil {
				return err
			}
		}
		if b.Disabled != nil && *b.Disabled != u.Disabled {
			if err := store.SetDisabled(c.ctx(), tx, u.ID, *b.Disabled); err != nil {
				return err
			}
			action := "user.enable"
			if *b.Disabled {
				action = "user.disable"
			}
			if err := c.audit(tx, action, "user", target, nil); err != nil {
				return err
			}
		}
		if b.Roles != nil {
			if err := c.replaceRoles(tx, u.ID, roles); err != nil {
				return err
			}
		}
		u, err = store.UserByID(c.ctx(), tx, u.ID)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("user")
	}
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, toUser(u))
	return nil
}

// resetPassword gives a user a new one-time password and ends their sessions and API tokens.
func (s *Server) resetPassword(c *call) error {
	u, err := s.pathUser(c)
	if err != nil {
		return err
	}
	otp := auth.OneTimePassword()
	hash, err := auth.HashPassword(c.ctx(), otp)
	if err != nil {
		return err
	}
	err = s.tx(c, func(tx pgx.Tx) error {
		if err := store.SetPassword(c.ctx(), tx, u.ID, hash, true); err != nil {
			return err
		}
		return c.audit(tx, "user.password_reset", "user", strconv.FormatInt(u.ID, 10), nil)
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"oneTimePassword": otp})
	return nil
}
