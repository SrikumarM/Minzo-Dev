// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// User is one account. PasswordHash is an argon2id PHC string.
type User struct {
	ID                 int64
	Username           string
	Email              string
	DisplayName        string
	PasswordHash       string
	MustChangePassword bool
	// OTPExpiresAt is when a one-time password stops working; nil for any other password.
	OTPExpiresAt *time.Time
	// LocalLogin and SSOLogin are the ways the user may sign in; at least one is on (ADR 0070).
	// LocalLogin, not an empty PasswordHash, says whether the account has a local password.
	LocalLogin, SSOLogin bool

	Disabled  bool
	CreatedAt time.Time
	UpdatedAt time.Time
	Roles     []Assignment
	// RBACVersion is the rbac_state version read with the user; a newer one than the cached role
	// matrix makes the matrix reload (plan R25).
	RBACVersion int64
	// MFAEnabled is true once the user confirmed a TOTP second factor; RequireMFA is the sign-in
	// setting read with the user (ADR 0048).
	MFAEnabled, RequireMFA bool
	// SessionVia is how the session the user was read through started ("password" or "oidc");
	// empty when not read through a session.
	SessionVia string
	// Initial marks the installation's first account, which cannot disable or delete itself.
	Initial bool
}

// Assignment is one role a user holds, globally (Project "") or in one project.
type Assignment struct {
	Role    string `json:"role"`
	Project string `json:"project"`
}

// userCols selects a users row aliased u, with its role assignments as JSON and the rbac_state
// version.
const userCols = `u.id, u.username, u.email, u.display_name, u.password_hash, u.must_change_password,
	u.otp_expires_at, u.local_login, u.sso_login, u.disabled, u.created_at, u.updated_at,
	coalesce((SELECT json_agg(json_build_object('role', ur.role_id, 'project', coalesce(p.name, ''))
		ORDER BY p.name NULLS FIRST, ur.role_id)
		FROM user_roles ur LEFT JOIN projects p ON p.id = ur.project_id
		WHERE ur.user_id = u.id), '[]'),
	(SELECT version FROM rbac_state),
	EXISTS (SELECT 1 FROM user_mfa m WHERE m.user_id = u.id AND m.confirmed_at IS NOT NULL),
	coalesce((SELECT require_mfa FROM auth_settings), false), u.initial`

func scanUser(row pgx.Row, extra ...any) (User, error) {
	var u User
	err := row.Scan(append([]any{&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.PasswordHash,
		&u.MustChangePassword, &u.OTPExpiresAt, &u.LocalLogin, &u.SSOLogin, &u.Disabled, &u.CreatedAt, &u.UpdatedAt, &u.Roles, &u.RBACVersion, &u.MFAEnabled, &u.RequireMFA, &u.Initial}, extra...)...)
	return u, err
}

// OTPExpired reports whether the user's password is a one-time password that no longer works.
func (u User) OTPExpired() bool {
	return u.MustChangePassword && u.OTPExpiresAt != nil && !u.OTPExpiresAt.After(time.Now())
}

// otpExpirySQL is the otp_expires_at of a password being stored: set when the boolean parameter
// mustChange makes it a one-time password, by the sign-in policy of that moment.
func otpExpirySQL(mustChange string) string {
	return "CASE WHEN " + mustChange + " THEN now() + (SELECT one_time_password_hours FROM auth_settings) * interval '1 hour' END"
}

// CreateUser inserts a user, the first one ever as the initial account; a username taken in any letter
// case returns ErrConflict. The user signs in with the password of hash, or through single sign-on
// when hash is empty; SetSignIn gives both.
func CreateUser(ctx context.Context, db DB, username, email, displayName, hash string, mustChange bool) (User, error) {
	var id int64
	err := db.QueryRow(ctx, `INSERT INTO users (username, email, display_name, password_hash, must_change_password, otp_expires_at, local_login, sso_login, initial)
		VALUES ($1, $2, $3, $4, $5, `+otpExpirySQL("$5")+`, $4 <> '', $4 = '', NOT EXISTS (SELECT 1 FROM users)) RETURNING id`, username, email, displayName, hash, mustChange).Scan(&id)
	if err != nil {
		return User{}, conflict(err)
	}
	return UserByID(ctx, db, id)
}

// UserByID returns the user with id, or ErrNotFound; a deleted user is not found.
func UserByID(ctx context.Context, db DB, id int64) (User, error) {
	u, err := scanUser(db.QueryRow(ctx, "SELECT "+userCols+" FROM users u WHERE u.id = $1 AND u.deleted_at IS NULL", id))
	return u, one(err)
}

// UserByName returns the user whose username matches name in any letter case, or ErrNotFound; a
// deleted user is not found.
func UserByName(ctx context.Context, db DB, name string) (User, error) {
	u, err := scanUser(db.QueryRow(ctx, "SELECT "+userCols+" FROM users u WHERE lower(u.username) = lower($1) AND u.deleted_at IS NULL", name))
	return u, one(err)
}

// AnyUserByName is UserByName that also finds a deleted user. A deleted account's username is
// suffixed with "#<id>" (see DeleteUser), so this no longer matches a deleted account by its old
// plain name; the bootstrap command that uses it then creates the account afresh.
func AnyUserByName(ctx context.Context, db DB, name string) (User, error) {
	u, err := scanUser(db.QueryRow(ctx, "SELECT "+userCols+" FROM users u WHERE lower(u.username) = lower($1)", name))
	return u, one(err)
}

// ListUsers returns up to limit users that are not deleted with an id above after, in id order: every user, or only
// the account owner when owner is not nil (a caller at Own scope, plan R18).
func ListUsers(ctx context.Context, db DB, owner *int64, after int64, limit int) ([]User, error) {
	rows, err := db.Query(ctx, "SELECT "+userCols+" FROM users u WHERE u.id > $1 AND u.deleted_at IS NULL AND ($3::bigint IS NULL OR "+OwnedUserSQL("u", "$3")+
		") ORDER BY u.id LIMIT $2", after, limit, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var us []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		us = append(us, u)
	}
	return us, rows.Err()
}

// UpdateProfile sets a user's display name and email.
func UpdateProfile(ctx context.Context, db DB, id int64, displayName, email string) error {
	return affected(db.Exec(ctx, `UPDATE users SET display_name = $2, email = $3, updated_at = now() WHERE id = $1`,
		id, displayName, email))
}

// LockUser locks the user's row until tx ends and returns the user as it is once the lock is
// held. Every change to a user's password, enabled state, roles or credentials takes this lock
// first, so such changes apply one after the other and none acts on a state another has ended.
func LockUser(ctx context.Context, tx pgx.Tx, id int64) (User, error) {
	if err := lockUser(ctx, tx, id); err != nil {
		return User{}, err
	}
	return UserByID(ctx, tx, id)
}

func lockUser(ctx context.Context, tx pgx.Tx, id int64) error {
	return affected(tx.Exec(ctx, "SELECT FROM users WHERE id = $1 FOR UPDATE", id))
}

// HoldCredential locks the user's row like LockUser and reports whether the session with
// sessionHash or the token with tokenID still exists once the lock is held. An action that mints
// a credential calls it first, so a reset, disable or password change that ended the caller's
// credential while the request was in flight refuses the action instead of missing its result.
func HoldCredential(ctx context.Context, tx pgx.Tx, userID int64, sessionHash []byte, tokenID int64) (bool, error) {
	if err := lockUser(ctx, tx, userID); err != nil {
		return false, err
	}
	var live bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sessions WHERE id_hash = $2 AND user_id = $1)
		OR EXISTS (SELECT 1 FROM api_tokens WHERE id = $3 AND user_id = $1)`, userID, sessionHash, tokenID).Scan(&live)
	return live, err
}

// SetSignIn sets the ways a user may sign in (ADR 0070) and ends the sessions that began with one it
// turns off. Turning Local on stores hash as a one-time password; turning it off deletes the password.
// API tokens and provider links stay.
func SetSignIn(ctx context.Context, tx pgx.Tx, id int64, local, sso bool, hash string) error {
	if err := lockUser(ctx, tx, id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `WITH s AS (DELETE FROM sessions WHERE user_id = $1 AND CASE via WHEN 'oidc' THEN NOT $3 ELSE NOT $2 END)
		UPDATE users SET sso_login = $3, local_login = $2, updated_at = now(),
			password_hash = CASE WHEN NOT $2 THEN '' WHEN local_login THEN password_hash ELSE $4 END,
			must_change_password = $2 AND (must_change_password OR NOT local_login),
			otp_expires_at = CASE WHEN $2 AND local_login THEN otp_expires_at ELSE `+otpExpirySQL("$2")+` END,
			failed_logins = CASE WHEN local_login = $2 THEN failed_logins ELSE 0 END,
			locked_until = CASE WHEN local_login = $2 THEN locked_until END
		WHERE id = $1`, id, local, sso, hash)
	return err
}

// SSOAccount says how single sign-on can find user id, whose email is or becomes email: it is linked to
// a provider's account already, or it is found by the email, which then no other user may share.
func SSOAccount(ctx context.Context, db DB, id int64, email string) (linked, shared bool, err error) {
	err = db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_identities WHERE user_id = $1),
		EXISTS (SELECT 1 FROM users WHERE id <> $1 AND deleted_at IS NULL AND lower(email) = lower($2))`, id, email).Scan(&linked, &shared)
	return linked, shared, err
}

// SetPassword stores a new password hash and revokes the user's API tokens, so a token
// that may have leaked alongside the old password stops working the moment the password changes.
// Only choosing a password in place of a one-time one keeps them: a reset has ended the old ones, so
// these are from before Local was turned on for a user of single sign-on.
// A reset (mustChange true) also deletes the user's sessions; a self-service change keeps them
// here and the handler ends only the caller's other sessions, so the caller stays signed in. It
// locks the user's row before deleting, so a credential minted by a transaction that held the
// lock is deleted too.
func SetPassword(ctx context.Context, tx pgx.Tx, id int64, hash string, mustChange bool) error {
	if err := lockUser(ctx, tx, id); err != nil {
		return err
	}
	// Setting a password clears the lockout counters: an admin reset unlocks a locked-out user, and a
	// self-change after a lockout expires starts clean.
	_, err := tx.Exec(ctx, `WITH s AS (DELETE FROM sessions WHERE user_id = $1 AND $3),
		t AS (DELETE FROM api_tokens WHERE user_id = $1 AND ($3 OR NOT (SELECT must_change_password FROM users WHERE id = $1)))
		UPDATE users SET password_hash = $2, must_change_password = $3, otp_expires_at = `+otpExpirySQL("$3")+`,
			failed_logins = 0, locked_until = NULL, updated_at = now() WHERE id = $1`,
		id, hash, mustChange)
	return err
}

// SetDisabled disables or enables a user. Disabling also deletes the user's sessions and API
// tokens, after locking the user's row as SetPassword does; enabling brings none back. Enabling
// also undeletes: only the bootstrap command reaches a deleted user by name (ADR 0052).
func SetDisabled(ctx context.Context, tx pgx.Tx, id int64, disabled bool) error {
	if err := lockUser(ctx, tx, id); err != nil {
		return err
	}
	// Enabling clears the lockout counters, so a lockout never outlives a deliberate re-enable.
	_, err := tx.Exec(ctx, `WITH s AS (DELETE FROM sessions WHERE user_id = $1 AND $2),
		t AS (DELETE FROM api_tokens WHERE user_id = $1 AND $2)
		UPDATE users SET disabled = $2, deleted_at = CASE WHEN $2 THEN deleted_at END,
			failed_logins = CASE WHEN $2 THEN failed_logins ELSE 0 END,
			locked_until = CASE WHEN $2 THEN locked_until ELSE NULL END,
			updated_at = now() WHERE id = $1`, id, disabled)
	return err
}

// LockedUntil returns when a user's account is locked until, or the zero time when it is not locked.
func LockedUntil(ctx context.Context, db DB, id int64) (time.Time, error) {
	var t *time.Time
	err := db.QueryRow(ctx, "SELECT locked_until FROM users WHERE id = $1", id).Scan(&t)
	if err != nil || t == nil {
		return time.Time{}, err
	}
	return *t, nil
}

// RecordLoginFailure counts one failed password sign-in and, when threshold > 0 and the count reaches
// it, locks the account for lockMinutes. One atomic statement, so concurrent attempts cannot miss a
// count. An expired lock is a fresh start: the count resets to 0 before this failure is added, so a
// user gets threshold new attempts after a lock ends rather than being re-locked by the next typo.
// The caller gates this on threshold > 0 and a non-admin account.
func RecordLoginFailure(ctx context.Context, db DB, id int64, threshold, lockMinutes int) error {
	_, err := db.Exec(ctx, `UPDATE users SET
		failed_logins = (CASE WHEN locked_until <= now() THEN 0 ELSE failed_logins END) + 1,
		locked_until = CASE
			WHEN $2 > 0 AND (CASE WHEN locked_until <= now() THEN 0 ELSE failed_logins END) + 1 >= $2 THEN now() + make_interval(mins => $3)
			WHEN locked_until <= now() THEN NULL
			ELSE locked_until END
		WHERE id = $1`, id, threshold, lockMinutes)
	return err
}

// ClearLoginFailures resets a user's lockout counters: on a correct password, an admin password reset
// and an enable.
func ClearLoginFailures(ctx context.Context, db DB, id int64) error {
	// Runs on every successful sign-in; the guard makes it a no-op write for the common case of an
	// account with nothing to clear.
	_, err := db.Exec(ctx, `UPDATE users SET failed_logins = 0, locked_until = NULL
		WHERE id = $1 AND (failed_logins <> 0 OR locked_until IS NOT NULL)`, id)
	return err
}

// ReplaceRoles makes want the user's role assignments and returns what it added and removed.
// It locks the user's row (LockUser), so two changes to one user apply one after the other. A
// project name in want that does not exist returns an error wrapping ErrNotFound, and a role added in a
// place it does not allow returns an ErrRolePlace.
func ReplaceRoles(ctx context.Context, tx pgx.Tx, userID int64, want []Assignment) (added, removed []Assignment, err error) {
	u, err := LockUser(ctx, tx, userID)
	if err != nil {
		return nil, nil, err
	}
	for _, a := range u.Roles {
		if !slices.Contains(want, a) {
			removed = append(removed, a)
		}
	}
	for _, a := range want {
		if !slices.Contains(u.Roles, a) {
			added = append(added, a)
		}
	}
	for _, a := range removed {
		if _, err := tx.Exec(ctx, `DELETE FROM user_roles WHERE user_id = $1 AND role_id = $2
			AND project_id IS NOT DISTINCT FROM (SELECT id FROM projects WHERE name = $3)`,
			userID, a.Role, a.Project); err != nil {
			return nil, nil, err
		}
	}
	for _, a := range added {
		if err := CheckPlace(ctx, tx, a); err != nil {
			return nil, nil, err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO user_roles (user_id, role_id, project_id)
			SELECT $1, $2, p.id FROM (SELECT NULL::bigint AS id WHERE $3 = ''
				UNION ALL SELECT id FROM projects WHERE name = $3 AND $3 <> '') p`,
			userID, a.Role, a.Project)
		if err != nil {
			return nil, nil, conflict(err)
		}
		if tag.RowsAffected() == 0 {
			return nil, nil, fmt.Errorf("project %q: %w", a.Project, ErrNotFound)
		}
	}
	return added, removed, nil
}

// CountEnabledGlobalAdmins returns how many enabled users hold the Admin role globally.
func CountEnabledGlobalAdmins(ctx context.Context, db DB) (int, error) {
	var n int
	err := db.QueryRow(ctx, `SELECT count(*) FROM users u JOIN user_roles ur ON ur.user_id = u.id
		WHERE ur.role_id = 'admin' AND ur.project_id IS NULL AND NOT u.disabled`).Scan(&n)
	return n, err
}

// DeleteUser deletes a user and frees the username for reuse. First it clears the user's own rows
// (roles, sessions, API tokens, sign-in identities, second factor, stars and personal notification
// channels), then it removes the users row outright. A user that history names - runs, approvals,
// leases or audit rows, all RESTRICT foreign keys that must keep pointing somewhere - cannot be
// removed, so that row is kept as a tombstone instead (ADR 0052): marked deleted and disabled, with
// its email and password cleared and its username suffixed with "#<id>" so the plain name is free.
// Either way the name a new user can take is released. Disable (SetDisabled) stays the reversible
// path; a deleted account is not revived by name. It locks the user's row first, as SetPassword does.
func DeleteUser(ctx context.Context, tx pgx.Tx, id int64) error {
	if err := lockUser(ctx, tx, id); err != nil {
		return err
	}
	for _, q := range []string{
		"DELETE FROM user_roles WHERE user_id = $1",
		"DELETE FROM sessions WHERE user_id = $1",
		"DELETE FROM api_tokens WHERE user_id = $1",
		"DELETE FROM user_identities WHERE user_id = $1",
		"DELETE FROM user_mfa_recovery WHERE user_id = $1",
		"DELETE FROM user_mfa WHERE user_id = $1",
		"DELETE FROM pipeline_favourites WHERE user_id = $1",
		"DELETE FROM pipeline_drafts WHERE user_id = $1",
		"DELETE FROM template_drafts WHERE user_id = $1",
		"DELETE FROM notification_channels WHERE user_id = $1",
	} {
		if _, err := tx.Exec(ctx, q, id); err != nil {
			return err
		}
	}
	// Try to remove the row outright, inside a savepoint: a failed statement aborts the whole
	// transaction otherwise, and we want to fall back to a tombstone when history pins the row.
	sp, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	tag, derr := sp.Exec(ctx, "DELETE FROM users WHERE id = $1 AND deleted_at IS NULL", id)
	if derr == nil {
		if tag.RowsAffected() == 0 {
			_ = sp.Rollback(ctx)
			return ErrNotFound
		}
		return sp.Commit(ctx)
	}
	_ = sp.Rollback(ctx)
	var pe *pgconn.PgError
	if !errors.As(derr, &pe) || pe.Code != "23503" { // not a foreign-key violation: a real error
		return derr
	}
	// History pins the row. Keep it as a tombstone and free the username. '!' is no argon2id PHC
	// string, so no password matches it.
	return affected(tx.Exec(ctx, `UPDATE users SET deleted_at = now(), disabled = true, email = '', password_hash = '!',
		must_change_password = false, username = username || '#' || id, updated_at = now()
		WHERE id = $1 AND deleted_at IS NULL`, id))
}

// MFAStatus is a user's second factor as the Users > Two-step tab lists it.
type MFAStatus struct {
	UserID       int64
	EnrolledAt   *time.Time
	RecoveryLeft int
}

// ListMFAStatus returns the confirmed second factors of the users in ids that have one.
func ListMFAStatus(ctx context.Context, db DB, ids []int64) (map[int64]MFAStatus, error) {
	rows, err := db.Query(ctx, `SELECT m.user_id, m.confirmed_at,
		(SELECT count(*) FROM user_mfa_recovery r WHERE r.user_id = m.user_id AND r.used_at IS NULL)
		FROM user_mfa m WHERE m.user_id = ANY($1) AND m.confirmed_at IS NOT NULL`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]MFAStatus{}
	for rows.Next() {
		var m MFAStatus
		if err := rows.Scan(&m.UserID, &m.EnrolledAt, &m.RecoveryLeft); err != nil {
			return nil, err
		}
		out[m.UserID] = m
	}
	return out, rows.Err()
}

// LoginStatus is what the user list says about a user's sign-ins: the last one (At nil before the
// first), how it was made ("password" or "oidc"), and whether a session is in use now.
type LoginStatus struct {
	At     *time.Time
	Via    *string
	Online bool
}

// ListLoginStatus returns the sign-in status of the users in ids. Online is a session used within
// five minutes: an open, visible web UI tab uses its session all the time, and SessionUser records
// a use at most once a minute.
func ListLoginStatus(ctx context.Context, db DB, ids []int64) (map[int64]LoginStatus, error) {
	rows, err := db.Query(ctx, `SELECT u.id, u.last_login_at, u.last_login_via, EXISTS (SELECT 1 FROM sessions s
		WHERE s.user_id = u.id AND s.expires_at > now() AND s.last_seen_at > now() - interval '5 minutes')
		FROM users u WHERE u.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]LoginStatus{}
	for rows.Next() {
		var id int64
		var l LoginStatus
		if err := rows.Scan(&id, &l.At, &l.Via, &l.Online); err != nil {
			return nil, err
		}
		out[id] = l
	}
	return out, rows.Err()
}
