// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/rbac"
	"minzo.dev/minzo/internal/server/store"
)

// administersAccounts reports whether the caller may read how other people's accounts sign in.
// users.view alone is held by every ordinary role, and a map of who lacks a second factor, has a live
// one-time password or is away is target selection for an attacker (F5).
func administersAccounts(c *call) bool {
	return c.p.Can(rbac.UsersEdit, "") || c.p.Can(rbac.UsersResetPassword, "")
}

// userView is toUser for the caller: without how the account signs in, unless the caller administers
// accounts or it is their own.
func userView(c *call, u store.User) userJSON {
	j := toUser(u)
	if u.ID != c.p.User.ID && !administersAccounts(c) {
		j.LocalLogin, j.SSOLogin, j.MustChangePassword, j.OTPExpiresAt, j.MFAEnabled = nil, nil, nil, nil, nil
	}
	return j
}

func (s *Server) users(c *call) error {
	limit, after, err := page(c)
	if err != nil {
		return err
	}
	// At Own scope a user sees their own account only (plan R18).
	us, err := store.ListUsers(c.ctx(), s.pool, globalListOwner(c, rbac.UsersView), after, limit)
	if err != nil {
		return err
	}
	// The second factor, the recovery codes left and the sign-ins are told only to a caller who
	// administers accounts, as userView does for how an account signs in.
	administers := administersAccounts(c)
	mfa, logins := map[int64]store.MFAStatus{}, map[int64]store.LoginStatus{}
	if administers {
		ids := make([]int64, len(us))
		for i, u := range us {
			ids[i] = u.ID
		}
		if mfa, err = store.ListMFAStatus(c.ctx(), s.pool, ids); err != nil {
			return err
		}
		if logins, err = store.ListLoginStatus(c.ctx(), s.pool, ids); err != nil {
			return err
		}
	}
	items := make([]userJSON, len(us))
	zero := 0
	for i, u := range us {
		items[i] = userView(c, u)
		if m, ok := mfa[u.ID]; ok {
			left := m.RecoveryLeft
			items[i].MFAEnrolledAt, items[i].RecoveryCodesLeft = optTS(m.EnrolledAt), &left
		} else if administers {
			// A caller who may read two-step sees an unenrolled user as "Off", not blank; one who
			// may not sees both fields omitted, so the column stays empty and never leaks who lacks a
			// second factor (F5).
			items[i].RecoveryCodesLeft = &zero
		}
		if l, ok := logins[u.ID]; ok {
			items[i].LastLoginAt, items[i].LastLoginVia, items[i].Online = optTS(l.At), l.Via, &l.Online
		}
	}
	writeJSON(c.w, http.StatusOK, paged(items, limit, func(u userJSON) int64 { return u.ID }))
	return nil
}

// pathUser loads the user named by the {id} path value and checks the route's permission on it:
// a caller who holds it at Own reaches only their own account (plan R18, R20).
func (s *Server) pathUser(c *call) (store.User, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.User{}, notFound("user")
	}
	u, err := store.UserByID(c.ctx(), s.pool, id)
	if errors.Is(err, store.ErrNotFound) {
		return u, notFound("user")
	}
	if err != nil {
		return u, err
	}
	return u, access(c, c.rt.Perm, "", u.ID == c.p.User.ID, "user")
}

func (s *Server) user(c *call) error {
	u, err := s.pathUser(c)
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, userView(c, u))
	return nil
}

// assignments checks a requested role list: known roles, valid project names, and no role twice in one
// place; several roles in one place add up (ADR 0072). A role id and a project may be typed in any case.
func (s *Server) assignments(c *call, in []roleJSON) ([]store.Assignment, error) {
	out := []store.Assignment{}
	for _, r := range in {
		a := store.Assignment{Role: strings.ToLower(r.Role)}
		if !s.rbac.Matrix().Known(a.Role) {
			return nil, badRequest("unknown role %q", r.Role)
		}
		if r.Project != nil {
			if !nameRule.MatchString(*r.Project) {
				return nil, badRequest("invalid project name %q", *r.Project)
			}
			a.Project = *r.Project
			if err := c.project(&a.Project); err != nil {
				return nil, err
			}
		}
		if slices.Contains(out, a) {
			return nil, badRequest("role %q twice in the same place", r.Role)
		}
		out = append(out, a)
	}
	return out, nil
}

// badPlace answers 400 to a role or project that is gone, and to a role that cannot be given there.
func badPlace(err error) error {
	var place *store.ErrRolePlace
	if errors.Is(err, store.ErrNotFound) || errors.As(err, &place) {
		return badRequest("%v", err)
	}
	return err
}

// replaceRoles applies want, writes one role.assign or role.revoke row per change and returns the
// removed assignments. Without Admin, a caller cannot change their own assignments, so no one makes
// themselves an approver; the caller's grants in each added or removed assignment's project must
// cover its role; and an added approver role needs approverRole (plan R27, ADR 0022 Guards).
func (s *Server) replaceRoles(c *call, tx pgx.Tx, userID int64, want []store.Assignment) ([]store.Assignment, error) {
	added, removed, err := store.ReplaceRoles(c.ctx(), tx, userID, want)
	if err != nil {
		return nil, badPlace(err)
	}
	changed := slices.Concat(added, removed)
	if userID == c.p.User.ID && len(changed) > 0 && !c.p.Holds(rbac.AdminRole, "") {
		return nil, refused(http.StatusForbidden, "self_assignment", "only an Admin can change their own role assignments")
	}
	if err := s.coversRoles(c, changed); err != nil {
		return nil, err
	}
	if err := approverRole(c, tx, added); err != nil {
		return nil, err
	}
	id := strconv.FormatInt(userID, 10)
	for _, a := range removed {
		if err := c.audit(tx, "role.revoke", "user", id, map[string]any{"role": toRole(a).Role, "project": toRole(a).Project}); err != nil {
			return nil, err
		}
	}
	for _, a := range added {
		if err := c.audit(tx, "role.assign", "user", id, map[string]any{"role": toRole(a).Role, "project": toRole(a).Project}); err != nil {
			return nil, err
		}
	}
	return removed, nil
}

// approverRole refuses with 403 approver_role an assignment in as whose role an environment's
// approval check names, unless the caller is a global Admin or holds that role in the
// assignment's project or globally. Approvers are matched by role id, not by grants, so without
// it a user administrator could create, reset or disable an approver account and approve as it
// (plan R27, ADR 0022 Guards).
func approverRole(c *call, tx pgx.Tx, as []store.Assignment) error {
	if c.p.Holds(rbac.AdminRole, "") {
		return nil
	}
	for _, a := range as {
		if c.p.Holds(a.Role, a.Project) {
			continue
		}
		envs, err := store.ApprovalChecksNaming(c.ctx(), tx, a.Role)
		if err != nil {
			return err
		}
		if len(envs) > 0 {
			return refused(http.StatusForbidden, "approver_role", "only an Admin or a holder of role %s can give it or act on its holders: "+
				"the approval check of %s names it", a.Role, envs[0])
		}
	}
	return nil
}

// globalAdmin is the assignment the last-Admin guard counts.
var globalAdmin = store.Assignment{Role: rbac.AdminRole}

// lastAdmin refuses with 409 last_admin when no enabled global Admin is left. The caller took
// store.LockBootstrap before its change, so two such changes apply one after the other (plan R28).
func lastAdmin(c *call, tx pgx.Tx) error {
	n, err := store.CountEnabledGlobalAdmins(c.ctx(), tx)
	if err == nil && n == 0 {
		return refused(http.StatusConflict, "last_admin", "this change would leave no enabled user with a global Admin assignment")
	}
	return err
}

// ownAccount refuses with 409 own_account when the caller may not disable or delete their own account
// u: the installation's first account never may, so that losing it always takes a second person.
func ownAccount(c *call, u store.User, verb string) error {
	if u.ID == c.p.User.ID && u.Initial {
		return refused(http.StatusConflict, "own_account", "the first administrator cannot %s their own account; another administrator can", verb)
	}
	return nil
}

// errNoSignIn refuses a user with both sign-in options off.
var errNoSignIn = badRequest("localLogin and ssoLogin cannot both be off; disable the user to stop every sign-in")

// ssoReachable refuses single sign-on for user id when no provider account could ever reach it: it is
// not linked yet, and its email is missing or also another user's (store.UserByEmail).
func ssoReachable(c *call, tx pgx.Tx, id int64, email string) error {
	linked, shared, err := store.SSOAccount(c.ctx(), tx, id, email)
	switch {
	case err != nil || linked:
		return err
	case email == "":
		return badRequest("single sign-on needs an email: it matches the user to the provider's account")
	case shared:
		return conflictErr("another user has the email %q, so single sign-on cannot tell them apart", email)
	}
	return nil
}

// createUser creates an account that signs in locally, with a one-time password returned once, through
// single sign-on, or both (ADR 0070).
func (s *Server) createUser(c *call) error {
	var b struct {
		Username, Email, DisplayName string
		Roles                        []roleJSON
		LocalLogin, SSOLogin         bool
	}
	b.LocalLogin = true
	if err := decode(c, &b); err != nil {
		return err
	}
	if !b.LocalLogin && !b.SSOLogin {
		return errNoSignIn
	}
	if !auth.UsernameRule.MatchString(b.Username) {
		return badRequest("%s", auth.UsernameHelp)
	}
	if err := checkProfile(b.DisplayName, b.Email); err != nil {
		return err
	}
	roles, err := s.assignments(c, b.Roles)
	if err != nil {
		return err
	}
	var otp, hash string
	if b.LocalLogin {
		otp = auth.OneTimePassword()
		if hash, err = auth.HashPassword(c.ctx(), otp); err != nil {
			return err
		}
	}
	var u store.User
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		if err := c.hold(tx); err != nil {
			return err
		}
		u, err = store.CreateUser(c.ctx(), tx, b.Username, b.Email, b.DisplayName, hash, b.LocalLogin)
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("username %q is taken", b.Username)
		}
		if err != nil {
			return err
		}
		if b.SSOLogin {
			if err := ssoReachable(c, tx, u.ID, u.Email); err != nil {
				return err
			}
			if err := store.SetSignIn(c.ctx(), tx, u.ID, b.LocalLogin, true, ""); err != nil {
				return err
			}
		}
		err = c.audit(tx, "user.create", "user", strconv.FormatInt(u.ID, 10), map[string]any{"username": u.Username, "email": u.Email,
			"displayName": u.DisplayName, "localLogin": b.LocalLogin, "ssoLogin": b.SSOLogin})
		if err != nil {
			return err
		}
		if _, err := s.replaceRoles(c, tx, u.ID, roles); err != nil {
			return err
		}
		u, err = store.UserByID(c.ctx(), tx, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	out := map[string]any{"user": toUser(u)}
	if b.LocalLogin {
		out["oneTimePassword"] = otp
	}
	writeJSON(c.w, http.StatusCreated, out)
	return nil
}

// updateUser changes a user's profile, sign-in options and roles. Absent fields stay as they are;
// "roles": [] removes every role. Turning the local sign-in on makes a one-time password, returned
// once. Disable and enable have their own routes.
func (s *Server) updateUser(c *call) error {
	var b struct {
		DisplayName, Email   *string
		Roles                *[]roleJSON
		LocalLogin, SSOLogin *bool
	}
	if err := decode(c, &b); err != nil {
		return err
	}
	var roles []store.Assignment
	if b.Roles != nil {
		var err error
		if roles, err = s.assignments(c, *b.Roles); err != nil {
			return err
		}
	}
	u, err := s.pathUser(c)
	if err != nil {
		return err
	}
	var otp, hash string
	if b.LocalLogin != nil && *b.LocalLogin {
		otp = auth.OneTimePassword()
		if hash, err = auth.HashPassword(c.ctx(), otp); err != nil {
			return err
		}
	}
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		if b.Roles != nil {
			if err := store.XactLock(c.ctx(), tx, store.LockBootstrap); err != nil {
				return err
			}
		}
		if err := c.hold(tx); err != nil {
			return err
		}
		if u, err = lockUser(c, tx, u.ID); err != nil {
			return err
		}
		if u.LocalLogin {
			otp = "" // the password they have stays
		}
		target := strconv.FormatInt(u.ID, 10)
		edits := map[string]any{}
		name, email := u.DisplayName, u.Email
		if b.DisplayName != nil && *b.DisplayName != name {
			name, edits["displayName"] = *b.DisplayName, *b.DisplayName
		}
		if b.Email != nil && *b.Email != email {
			email, edits["email"] = *b.Email, *b.Email
		}
		_, emailChanged := edits["email"]
		profile := len(edits) > 0
		local, sso := u.LocalLogin, u.SSOLogin
		if b.LocalLogin != nil && *b.LocalLogin != local {
			local, edits["localLogin"] = *b.LocalLogin, *b.LocalLogin
		}
		if b.SSOLogin != nil && *b.SSOLogin != sso {
			sso, edits["ssoLogin"] = *b.SSOLogin, *b.SSOLogin
		}
		signIn := local != u.LocalLogin || sso != u.SSOLogin
		if signIn || emailChanged {
			// A new way into the account, or a new email an SSO provider may link by, is a password
			// reset in all but name, so it takes that route's permission and a signed-in session too.
			if c.caller.Via != auth.ViaSession {
				return forbidden("session_only", "changing a user's email or how they sign in needs a signed-in browser session, not an API token")
			}
			if err := allowed(c, rbac.UsersResetPassword, "", u.ID == c.p.User.ID); err != nil {
				return err
			}
		}
		if signIn && !local && !sso {
			return errNoSignIn
		}
		if emailChanged || signIn {
			// Changing an account's email can hand the account to someone else: a provider with
			// linkByEmail binds a fresh SSO identity to whatever account already holds the verified
			// address (api/sso.go ssoNewUser), so an email change takes over the account exactly as a
			// password reset does, and so does a new way to sign in. Hold both to the same guards, so a
			// user administrator cannot take over an account more powerful than their own (ADR 0022
			// Guards).
			if err := s.coversRoles(c, u.Roles); err != nil {
				return err
			}
			if err := approverRole(c, tx, u.Roles); err != nil {
				return err
			}
			if sso {
				if err := ssoReachable(c, tx, u.ID, email); err != nil {
					return err
				}
			}
		}
		if profile {
			if err := checkProfile(name, email); err != nil {
				return err
			}
			if err := store.UpdateProfile(c.ctx(), tx, u.ID, name, email); err != nil {
				return err
			}
		}
		if signIn {
			if err := store.SetSignIn(c.ctx(), tx, u.ID, local, sso, hash); err != nil {
				return err
			}
		}
		if len(edits) > 0 {
			if err := c.audit(tx, "user.update", "user", target, changed(edits,
				map[string]any{"displayName": u.DisplayName, "email": u.Email, "localLogin": u.LocalLogin, "ssoLogin": u.SSOLogin},
				map[string]any{"displayName": name, "email": email, "localLogin": local, "ssoLogin": sso})); err != nil {
				return err
			}
		}
		if b.Roles != nil {
			removed, err := s.replaceRoles(c, tx, u.ID, roles)
			if err != nil {
				return err
			}
			if slices.Contains(removed, globalAdmin) {
				if err := lastAdmin(c, tx); err != nil {
					return err
				}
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
	writeJSON(c.w, http.StatusOK, struct {
		userJSON
		OneTimePassword string `json:"oneTimePassword,omitempty"`
	}{toUser(u), otp})
	return nil
}

// resetPassword gives a user a new one-time password and ends their sessions and API tokens. It
// takes over the account, so the caller must hold every grant the user holds, and every approver
// role (ADR 0022 Guards).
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
		if err := c.hold(tx); err != nil {
			return err
		}
		if u, err = lockUser(c, tx, u.ID); err != nil {
			return err
		}
		if err := s.coversRoles(c, u.Roles); err != nil {
			return err
		}
		if err := approverRole(c, tx, u.Roles); err != nil {
			return err
		}
		if !u.LocalLogin {
			return errLocalOff
		}
		if err := store.SetPassword(c.ctx(), tx, u.ID, hash, true); err != nil {
			return err
		}
		if u, err = store.UserByID(c.ctx(), tx, u.ID); err != nil {
			return err
		}
		return c.audit(tx, "user.password_reset", "user", strconv.FormatInt(u.ID, 10), nil)
	})
	if err != nil {
		return err
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"oneTimePassword": otp, "oneTimePasswordExpiresAt": optTS(u.OTPExpiresAt)})
	return nil
}

// lockUser locks user id, or answers 404 when another admin deleted the user since it was loaded.
func lockUser(c *call, tx pgx.Tx, id int64) (store.User, error) {
	u, err := store.LockUser(c.ctx(), tx, id)
	if errors.Is(err, store.ErrNotFound) {
		return u, notFound("user")
	}
	return u, err
}

// setDisabled disables or enables a user; disabling ends their sessions and API tokens. Both need
// every grant the user holds, so a user administrator cannot lock out a more powerful account;
// disable also needs every approver role the user holds (ADR 0022 Guards); and disabling the
// last enabled global Admin, or yourself as the first account, is refused (plan R28).
func (s *Server) setDisabled(disabled bool) func(*call) error {
	action := map[bool]string{true: "user.disable", false: "user.enable"}[disabled]
	return func(c *call) error {
		u, err := s.pathUser(c)
		if err != nil {
			return err
		}
		err = s.tx(c, func(tx pgx.Tx) (err error) {
			if err := store.XactLock(c.ctx(), tx, store.LockBootstrap); err != nil {
				return err
			}
			if u, err = lockUser(c, tx, u.ID); err != nil {
				return err
			}
			if err := s.coversRoles(c, u.Roles); err != nil {
				return err
			}
			if disabled {
				if err := ownAccount(c, u, "disable"); err != nil {
					return err
				}
				if err := approverRole(c, tx, u.Roles); err != nil {
					return err
				}
			}
			if u.Disabled == disabled {
				return nil
			}
			if err := store.SetDisabled(c.ctx(), tx, u.ID, disabled); err != nil {
				return err
			}
			if disabled && slices.Contains(u.Roles, globalAdmin) {
				if err := lastAdmin(c, tx); err != nil {
					return err
				}
			}
			if err := c.audit(tx, action, "user", itoa(u.ID), nil); err != nil {
				return err
			}
			u, err = store.UserByID(c.ctx(), tx, u.ID)
			return err
		})
		if err != nil {
			return err
		}
		writeJSON(c.w, http.StatusOK, userView(c, u))
		return nil
	}
}

// deleteUser deletes a user (ADR 0052): the row stays, so the history that names the user stays.
// The body must confirm the username. It needs the disable guards: every grant the user holds and
// every approver role. Only a global Admin may delete themselves, and not as the first account; the
// last enabled global Admin is never deleted (plan R28).
func (s *Server) deleteUser(c *call) error {
	var b struct{ Confirm string }
	if err := decode(c, &b); err != nil {
		return err
	}
	u, err := s.pathUser(c)
	if err != nil {
		return err
	}
	if u.ID == c.p.User.ID && !slices.Contains(u.Roles, globalAdmin) {
		return refused(http.StatusConflict, "own_account", "you cannot delete your own account")
	}
	if b.Confirm != u.Username { // a username never changes, so no lock is needed to compare it
		return refused(http.StatusBadRequest, "confirm_mismatch", "confirm must be the username %q exactly", u.Username)
	}
	err = s.tx(c, func(tx pgx.Tx) (err error) {
		if err := store.XactLock(c.ctx(), tx, store.LockBootstrap); err != nil {
			return err
		}
		if u, err = lockUser(c, tx, u.ID); err != nil {
			return err
		}
		if err := s.coversRoles(c, u.Roles); err != nil {
			return err
		}
		if err := ownAccount(c, u, "delete"); err != nil {
			return err
		}
		if err := approverRole(c, tx, u.Roles); err != nil {
			return err
		}
		// The audit row comes first: it names its actor, who may be the user this deletes.
		if err := c.audit(tx, "user.delete", "user", itoa(u.ID), map[string]any{"username": u.Username, "roles": toRoles(u.Roles)}); err != nil {
			return err
		}
		if err := store.DeleteUser(c.ctx(), tx, u.ID); err != nil {
			return err
		}
		if slices.Contains(u.Roles, globalAdmin) {
			return lastAdmin(c, tx)
		}
		return nil
	})
	if errors.Is(err, store.ErrNotFound) {
		return notFound("user")
	}
	if err != nil {
		return err
	}
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}
