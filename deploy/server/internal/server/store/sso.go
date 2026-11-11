// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// AuthSettings are the sign-in settings (ADR 0048).
type AuthSettings struct {
	RequireSSO bool `json:"requireSso"`
	RequireMFA bool `json:"requireMfa"`
}

// GetAuthSettings returns the sign-in settings.
func GetAuthSettings(ctx context.Context, db DB) (AuthSettings, error) {
	var s AuthSettings
	err := db.QueryRow(ctx, "SELECT require_sso, require_mfa FROM auth_settings").Scan(&s.RequireSSO, &s.RequireMFA)
	return s, err
}

// SetAuthSettings replaces the sign-in settings.
func SetAuthSettings(ctx context.Context, db DB, s AuthSettings) error {
	_, err := db.Exec(ctx, "UPDATE auth_settings SET require_sso = $1, require_mfa = $2, updated_at = now()", s.RequireSSO, s.RequireMFA)
	return err
}

// GroupRole maps an identity provider group to a role, global (Project "") or in one project.
type GroupRole struct {
	Group   string `json:"group"`
	Role    string `json:"role"`
	Project string `json:"project"`
}

// OIDCProvider is one OpenID Connect provider. Secret is the sealed client secret; it never leaves
// the server.
type OIDCProvider struct {
	ID             int64       `json:"id"`
	Name           string      `json:"name"`
	Issuer         string      `json:"issuer"`
	ClientID       string      `json:"clientId"`
	Secret         []byte      `json:"-"`
	Scopes         string      `json:"scopes"`
	ButtonLabel    string      `json:"buttonLabel"`
	Enabled        bool        `json:"enabled"`
	AllowedDomains []string    `json:"allowedDomains"`
	GroupClaim     string      `json:"groupClaim"`
	GroupRoles     []GroupRole `json:"groupRoles"`
	AutoCreate     bool        `json:"autoCreate"`
	LinkByEmail    bool        `json:"linkByEmail"`
	AllowPrivate   bool        `json:"allowPrivate"`
	Updated        time.Time   `json:"updatedAt"`
}

const providerCols = `id, name, issuer, client_id, client_secret, scopes, button_label, enabled, allowed_domains,
	group_claim, group_roles, auto_create, link_by_email, allow_private, updated_at`

func scanProvider(r pgx.Row) (p OIDCProvider, err error) {
	err = r.Scan(&p.ID, &p.Name, &p.Issuer, &p.ClientID, &p.Secret, &p.Scopes, &p.ButtonLabel, &p.Enabled, &p.AllowedDomains,
		&p.GroupClaim, &p.GroupRoles, &p.AutoCreate, &p.LinkByEmail, &p.AllowPrivate, &p.Updated)
	return p, err
}

// ListOIDCProviders returns every provider by name.
func ListOIDCProviders(ctx context.Context, db DB) ([]OIDCProvider, error) {
	rows, err := db.Query(ctx, "SELECT "+providerCols+" FROM oidc_providers ORDER BY lower(name)")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (OIDCProvider, error) { return scanProvider(r) })
}

// GetOIDCProvider returns provider id or ErrNotFound.
func GetOIDCProvider(ctx context.Context, db DB, id int64) (OIDCProvider, error) {
	p, err := scanProvider(db.QueryRow(ctx, "SELECT "+providerCols+" FROM oidc_providers WHERE id = $1", id))
	return p, one(err)
}

// SaveOIDCProvider inserts p when p.ID is 0, else updates it; a nil Secret on update keeps the
// stored one. ErrConflict: the name is taken; ErrNotFound: no provider p.ID.
func SaveOIDCProvider(ctx context.Context, db DB, p OIDCProvider) (int64, error) {
	if p.AllowedDomains == nil {
		p.AllowedDomains = []string{}
	}
	if p.GroupRoles == nil {
		p.GroupRoles = []GroupRole{}
	}
	if p.ID == 0 {
		err := db.QueryRow(ctx, `INSERT INTO oidc_providers (name, issuer, client_id, client_secret, scopes, button_label, enabled,
			allowed_domains, group_claim, group_roles, auto_create, link_by_email, allow_private)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13) RETURNING id`,
			p.Name, p.Issuer, p.ClientID, p.Secret, p.Scopes, p.ButtonLabel, p.Enabled, p.AllowedDomains, p.GroupClaim, p.GroupRoles,
			p.AutoCreate, p.LinkByEmail, p.AllowPrivate).Scan(&p.ID)
		return p.ID, conflict(err)
	}
	tag, err := db.Exec(ctx, `UPDATE oidc_providers SET name = $2, issuer = $3, client_id = $4, client_secret = coalesce($5, client_secret),
		scopes = $6, button_label = $7, enabled = $8, allowed_domains = $9, group_claim = $10, group_roles = $11, auto_create = $12,
		link_by_email = $13, allow_private = $14, updated_at = now() WHERE id = $1`,
		p.ID, p.Name, p.Issuer, p.ClientID, p.Secret, p.Scopes, p.ButtonLabel, p.Enabled, p.AllowedDomains, p.GroupClaim, p.GroupRoles,
		p.AutoCreate, p.LinkByEmail, p.AllowPrivate)
	if err != nil {
		return 0, conflict(err)
	}
	if tag.RowsAffected() == 0 {
		return 0, ErrNotFound
	}
	return p.ID, nil
}

// DeleteOIDCProvider deletes provider id. Its users and their identities stay, and the role
// assignments its mapping made become hand-made ones.
func DeleteOIDCProvider(ctx context.Context, db DB, id int64) error {
	if _, err := db.Exec(ctx, "UPDATE user_roles SET source = '' WHERE source = $1", RoleSource(id)); err != nil {
		return err
	}
	return affected(db.Exec(ctx, "DELETE FROM oidc_providers WHERE id = $1", id))
}

// RoleSource is the user_roles.source of the assignments provider id's mapping made.
func RoleSource(id int64) string { return fmt.Sprintf("oidc:%d", id) }

// IdentityUser returns the user linked to the provider account (issuer, subject), or ErrNotFound.
func IdentityUser(ctx context.Context, db DB, issuer, subject string) (User, error) {
	u, err := scanUser(db.QueryRow(ctx, "SELECT "+userCols+` FROM user_identities i JOIN users u ON u.id = i.user_id
		WHERE i.issuer = $1 AND i.subject = $2`, issuer, subject))
	return u, one(err)
}

// LinkIdentity links the provider account (issuer, subject) to user, or records its sign-in when
// it is linked already.
func LinkIdentity(ctx context.Context, db DB, issuer, subject string, userID int64) error {
	_, err := db.Exec(ctx, `INSERT INTO user_identities (issuer, subject, user_id) VALUES ($1, $2, $3)
		ON CONFLICT (issuer, subject) DO UPDATE SET last_login_at = now()`, issuer, subject, userID)
	return err
}

// UserByEmail returns the one user whose email matches in any letter case; none or several return
// ErrNotFound, so an ambiguous email never links.
func UserByEmail(ctx context.Context, db DB, email string) (User, error) {
	rows, err := db.Query(ctx, "SELECT "+userCols+" FROM users u WHERE lower(u.email) = lower($1) LIMIT 2", email)
	if err != nil {
		return User{}, err
	}
	us, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (User, error) { return scanUser(r) })
	if err != nil {
		return User{}, err
	}
	if len(us) != 1 {
		return User{}, ErrNotFound
	}
	return us[0], nil
}

// SyncSourcedRoles applies a provider mapping's wanted assignments to a user, under the user's
// row lock: in each scope (global or a project) it sets the wanted role where the user holds none
// or one source made, and removes source's assignments the mapping no longer wants. An assignment
// an admin made is never touched. A project in want that does not exist is skipped. keep reports
// whether removing an assignment is allowed; it guards the last global Admin.
func SyncSourcedRoles(ctx context.Context, tx pgx.Tx, userID int64, source string, want []Assignment, keep func(Assignment) (bool, error)) (added, removed []Assignment, err error) {
	if err := lockUser(ctx, tx, userID); err != nil {
		return nil, nil, err
	}
	rows, err := tx.Query(ctx, `SELECT ur.role_id, coalesce(p.name, ''), ur.source FROM user_roles ur
		LEFT JOIN projects p ON p.id = ur.project_id WHERE ur.user_id = $1`, userID)
	if err != nil {
		return nil, nil, err
	}
	type held struct {
		a      Assignment
		source string
	}
	cur, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (h held, err error) {
		err = r.Scan(&h.a.Role, &h.a.Project, &h.source)
		return h, err
	})
	if err != nil {
		return nil, nil, err
	}
	scope := map[string]held{}
	for _, h := range cur {
		scope[h.a.Project] = h
	}
	wanted := map[string]bool{}
	for _, w := range want {
		wanted[w.Project] = true
		h, ok := scope[w.Project]
		if ok && (h.source != source || h.a == w) {
			continue
		}
		if ok {
			if k, err := keep(h.a); err != nil || !k {
				if err != nil {
					return nil, nil, err
				}
				continue
			}
			if err := deleteAssignment(ctx, tx, userID, h.a); err != nil {
				return nil, nil, err
			}
			removed = append(removed, h.a)
		}
		tag, err := tx.Exec(ctx, `INSERT INTO user_roles (user_id, role_id, project_id, source)
			SELECT $1, $2, p.id, $4 FROM (SELECT NULL::bigint AS id WHERE $3 = ''
				UNION ALL SELECT id FROM projects WHERE name = $3 AND $3 <> '') p`, userID, w.Role, w.Project, source)
		if err != nil {
			return nil, nil, conflict(err)
		}
		if tag.RowsAffected() > 0 {
			added = append(added, w)
		}
	}
	for _, h := range cur {
		if h.source != source || wanted[h.a.Project] {
			continue
		}
		if k, err := keep(h.a); err != nil || !k {
			if err != nil {
				return nil, nil, err
			}
			continue
		}
		if err := deleteAssignment(ctx, tx, userID, h.a); err != nil {
			return nil, nil, err
		}
		removed = append(removed, h.a)
	}
	return added, removed, nil
}

func deleteAssignment(ctx context.Context, tx pgx.Tx, userID int64, a Assignment) error {
	_, err := tx.Exec(ctx, `DELETE FROM user_roles WHERE user_id = $1 AND role_id = $2
		AND project_id IS NOT DISTINCT FROM (SELECT id FROM projects WHERE name = $3)`, userID, a.Role, a.Project)
	return err
}

// MFA is a user's TOTP second factor. Secret is sealed.
type MFA struct {
	Secret    []byte
	Confirmed bool
	// Offset is the device clock's drift in time steps, set by a resync.
	Offset int64
}

// GetMFA returns the user's second factor, or ErrNotFound.
func GetMFA(ctx context.Context, db DB, userID int64) (MFA, error) {
	var m MFA
	err := db.QueryRow(ctx, "SELECT secret, confirmed_at IS NOT NULL, offset_steps FROM user_mfa WHERE user_id = $1", userID).Scan(&m.Secret, &m.Confirmed, &m.Offset)
	return m, one(err)
}

// StartMFA stores a new unconfirmed secret for the user, replacing an unconfirmed one. A confirmed
// one is not replaced: ErrConflict.
func StartMFA(ctx context.Context, db DB, userID int64, sealed []byte) error {
	tag, err := db.Exec(ctx, `INSERT INTO user_mfa (user_id, secret) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET secret = $2, last_step = 0, offset_steps = 0 WHERE user_mfa.confirmed_at IS NULL`, userID, sealed)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

// UseStep records time step as the user's last accepted one and reports whether it is later than
// the previous; a code at or before it is a replay.
func UseStep(ctx context.Context, db DB, userID, step int64) (bool, error) {
	tag, err := db.Exec(ctx, "UPDATE user_mfa SET last_step = $2 WHERE user_id = $1 AND last_step < $2", userID, step)
	return tag.RowsAffected() == 1, err
}

// ResyncMFA stores the drift of a confirmed second factor and records second as the last accepted
// step, provided first is later than the last accepted one: codes already used cannot resync.
// It reports whether it did.
func ResyncMFA(ctx context.Context, db DB, userID, offset, first, second int64) (bool, error) {
	tag, err := db.Exec(ctx, `UPDATE user_mfa SET offset_steps = $2, last_step = $4
		WHERE user_id = $1 AND confirmed_at IS NOT NULL AND last_step < $3`, userID, offset, first, second)
	return tag.RowsAffected() == 1, err
}

// ConfirmMFA marks the second factor confirmed and replaces the recovery codes with hashes.
func ConfirmMFA(ctx context.Context, tx pgx.Tx, userID int64, hashes [][]byte) error {
	if err := affected(tx.Exec(ctx, "UPDATE user_mfa SET confirmed_at = now() WHERE user_id = $1 AND confirmed_at IS NULL", userID)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM user_mfa_recovery WHERE user_id = $1", userID); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := tx.Exec(ctx, "INSERT INTO user_mfa_recovery (user_id, code_hash) VALUES ($1, $2)", userID, h); err != nil {
			return err
		}
	}
	return nil
}

// UseRecoveryCode spends one unused recovery code and reports whether there was one.
func UseRecoveryCode(ctx context.Context, db DB, userID int64, hash []byte) (bool, error) {
	tag, err := db.Exec(ctx, "UPDATE user_mfa_recovery SET used_at = now() WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL", userID, hash)
	return tag.RowsAffected() == 1, err
}

// RecoveryCodesLeft counts the user's unused recovery codes.
func RecoveryCodesLeft(ctx context.Context, db DB, userID int64) (int, error) {
	var n int
	err := db.QueryRow(ctx, "SELECT count(*) FROM user_mfa_recovery WHERE user_id = $1 AND used_at IS NULL", userID).Scan(&n)
	return n, err
}

// DeleteMFA removes the user's second factor and recovery codes; ErrNotFound when there is none.
func DeleteMFA(ctx context.Context, db DB, userID int64) error {
	if _, err := db.Exec(ctx, "DELETE FROM user_mfa_recovery WHERE user_id = $1", userID); err != nil {
		return err
	}
	return affected(db.Exec(ctx, "DELETE FROM user_mfa WHERE user_id = $1", userID))
}

// UniqueUsername returns base, or base-2, base-3 ... up to base-99, whichever no user has.
func UniqueUsername(ctx context.Context, db DB, base string) (string, error) {
	rows, err := db.Query(ctx, "SELECT lower(username) FROM users WHERE lower(username) = lower($1) OR lower(username) LIKE lower($1) || '-%'", base)
	if err != nil {
		return "", err
	}
	taken, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	name := base
	for i := 2; slices.Contains(taken, strings.ToLower(name)); i++ {
		if i > 99 {
			return "", errors.New("no free username")
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
	return name, nil
}
