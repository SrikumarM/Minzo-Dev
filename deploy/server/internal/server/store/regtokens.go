// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// RegToken describes a registration token (plan R33, ADR 0022, ADR 0056). The value itself is
// never stored.
type RegToken struct {
	ID                  int64
	Name                string
	AllowedPools        []string
	AllowedEnvironments []string // project/environment
	AutoCreate          bool
	StartDisabled       bool
	// OwnAgentsOnly: the token may re-register an agent name only when it registered that name
	// itself (ADR 0056).
	OwnAgentsOnly bool
	ExpiresAt     time.Time
	MaxUses       *int // nil: unlimited
	Uses          int
	LastUsedAt    *time.Time
	RotatedAt     *time.Time
	RevokedAt     *time.Time
	CreatedBy     *int64
	CreatedByName string // the creator's username, "" when there is none
	CreatedAt     time.Time
}

// regTokenCols reads a registration_tokens row t and its creator u, joined by regTokenUser.
const regTokenCols = `t.id, t.name, t.allowed_pools, t.allowed_environments, t.auto_create, t.start_disabled,
	t.own_agents_only, t.expires_at, t.max_uses, t.uses, t.last_used_at, t.rotated_at, t.revoked_at, t.created_by,
	coalesce(u.username, ''), t.created_at`

const regTokenUser = " LEFT JOIN users u ON u.id = t.created_by"

func scanRegToken(row pgx.Row) (RegToken, error) {
	var t RegToken
	err := row.Scan(&t.ID, &t.Name, &t.AllowedPools, &t.AllowedEnvironments, &t.AutoCreate, &t.StartDisabled,
		&t.OwnAgentsOnly, &t.ExpiresAt, &t.MaxUses, &t.Uses, &t.LastUsedAt, &t.RotatedAt, &t.RevokedAt, &t.CreatedBy,
		&t.CreatedByName, &t.CreatedAt)
	return t, err
}

// CreateRegToken stores t, keyed by the SHA-256 of its value. ID, Uses, LastUsedAt, RotatedAt,
// RevokedAt, CreatedByName and CreatedAt are ignored. A zero ExpiresAt is refused rather than
// written: expires_at is NOT NULL, so a caller that forgets it would otherwise store year 1 and
// get a token that is already expired.
func CreateRegToken(ctx context.Context, db DB, t RegToken, hash []byte) (RegToken, error) {
	if t.ExpiresAt.IsZero() {
		return RegToken{}, errors.New("a registration token needs an expiry")
	}
	return scanRegToken(db.QueryRow(ctx, `WITH t AS (INSERT INTO registration_tokens (name, token_hash, allowed_pools,
			allowed_environments, auto_create, start_disabled, own_agents_only, expires_at, max_uses, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING *)
		SELECT `+regTokenCols+" FROM t"+regTokenUser,
		t.Name, hash, t.AllowedPools, t.AllowedEnvironments, t.AutoCreate, t.StartDisabled, t.OwnAgentsOnly, t.ExpiresAt,
		t.MaxUses, t.CreatedBy))
}

// RegTokenByID returns token id, or ErrNotFound.
func RegTokenByID(ctx context.Context, db DB, id int64) (RegToken, error) {
	t, err := scanRegToken(db.QueryRow(ctx, "SELECT "+regTokenCols+" FROM registration_tokens t"+regTokenUser+
		" WHERE t.id = $1", id))
	return t, one(err)
}

// ListRegTokens returns up to limit tokens with an id above after, in id order, revoked and
// expired ones included. A non-nil owner keeps only the ones that user created (plan R18).
func ListRegTokens(ctx context.Context, db DB, owner *int64, after int64, limit int) ([]RegToken, error) {
	rows, err := db.Query(ctx, "SELECT "+regTokenCols+" FROM registration_tokens t"+regTokenUser+
		" WHERE ($1::bigint IS NULL OR "+OwnedRegTokenSQL("t", "$1")+") AND t.id > $2 ORDER BY t.id LIMIT $3",
		owner, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (RegToken, error) { return scanRegToken(r) })
}

// RevokeRegToken revokes token id; revoking it again keeps the first time.
func RevokeRegToken(ctx context.Context, db DB, id int64) error {
	return affected(db.Exec(ctx, "UPDATE registration_tokens SET revoked_at = coalesce(revoked_at, now()) WHERE id = $1", id))
}

// DeleteRevokedRegToken deletes revoked token id unless an agent still names it, and returns how
// many agents do (0 when it was deleted).
func DeleteRevokedRegToken(ctx context.Context, db DB, id int64) (int, error) {
	var n int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM agents WHERE registration_token_id = $1", id).Scan(&n); err != nil || n > 0 {
		return n, err
	}
	return 0, affected(db.Exec(ctx, "DELETE FROM registration_tokens WHERE id = $1 AND revoked_at IS NOT NULL", id))
}

// ErrNotExtended is RenewRegToken refusing an expiry that is not later than the token's own.
var ErrNotExtended = errors.New("renewal does not extend the token")

// RenewRegToken sets the expiry of token id to expires and returns the token as the list shows it.
// It touches nothing else and refuses a revoked token with ErrNotFound, so a revoke that commits
// between the caller's read and this update is reported, not overwritten (ADR 0025). The update
// itself holds expires_at < expires, so a shorter renewal that commits later can never shrink a
// longer one: it gets ErrNotExtended.
// shortcut: renewal keeps the use count, so a used-up token stays used up, never resets uses,
// when operators ask for a reset on renewal (TD-116).
func RenewRegToken(ctx context.Context, db DB, id int64, expires time.Time) (RegToken, error) {
	t, err := scanRegToken(db.QueryRow(ctx, `WITH t AS (UPDATE registration_tokens SET expires_at = $2
			WHERE id = $1 AND revoked_at IS NULL AND expires_at < $2 RETURNING *)
		SELECT `+regTokenCols+" FROM t"+regTokenUser, id, expires))
	if errors.Is(err, pgx.ErrNoRows) {
		var live bool
		if db.QueryRow(ctx, "SELECT true FROM registration_tokens WHERE id = $1 AND revoked_at IS NULL", id).Scan(&live) == nil {
			return RegToken{}, ErrNotExtended
		}
	}
	return t, one(err)
}

// RotateRegToken replaces token id's value hash, so the old value stops at once, and sets its
// expiry to expires, because a fresh value on a token that expires tomorrow is of no use to the
// autoscaler it was minted for (plan R36, ADR 0056). It refuses a revoked token with ErrNotFound.
func RotateRegToken(ctx context.Context, db DB, id int64, hash []byte, expires time.Time) (RegToken, error) {
	if err := affected(db.Exec(ctx, `UPDATE registration_tokens SET token_hash = $2, rotated_at = now(), expires_at = $3
		WHERE id = $1 AND revoked_at IS NULL`, id, hash, expires)); err != nil {
		return RegToken{}, err
	}
	return RegTokenByID(ctx, db, id)
}

// EditRegToken sets the name, pools, environments, startDisabled, ownAgentsOnly and maxUses of
// token id from t and returns it. It refuses a revoked token with ErrNotFound, so a revoke that
// commits between the caller's read and this update is not undone. The expiry moves only through
// RenewRegToken. Agents the token already registered keep their pool.
func EditRegToken(ctx context.Context, db DB, id int64, t RegToken) (RegToken, error) {
	if err := affected(db.Exec(ctx, `UPDATE registration_tokens SET name = $2, allowed_pools = $3, allowed_environments = $4,
		start_disabled = $5, own_agents_only = $6, max_uses = $7 WHERE id = $1 AND revoked_at IS NULL`,
		id, t.Name, t.AllowedPools, t.AllowedEnvironments, t.StartDisabled, t.OwnAgentsOnly, t.MaxUses)); err != nil {
		return RegToken{}, err
	}
	return RegTokenByID(ctx, db, id)
}

// MissingTarget returns the first of pools and environments (project/environment) that does not
// exist, as `pool "name"` or `environment "project/name"`, or "" when all exist (ADR 0022,
// registration tokens).
func MissingTarget(ctx context.Context, db DB, pools, environments []string) (string, error) {
	var missing string
	err := db.QueryRow(ctx, `SELECT coalesce(
		(SELECT format('pool "%s"', n) FROM unnest($1::text[]) WITH ORDINALITY AS x(n, i)
			WHERE NOT EXISTS (SELECT FROM pools WHERE name = n) ORDER BY i LIMIT 1),
		(SELECT format('environment "%s"', n) FROM unnest($2::text[]) WITH ORDINALITY AS x(n, i)
			WHERE NOT EXISTS (SELECT FROM environments e JOIN projects p ON p.id = e.project_id WHERE p.name || '/' || e.name = n)
			ORDER BY i LIMIT 1), '')`, pools, environments).Scan(&missing)
	return missing, err
}
