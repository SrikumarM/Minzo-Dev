// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// The registration_tokens.kind values.
const (
	KindToken = "token"
	KindRobot = "robot"
)

// RegToken describes a registration token or a robot (plan R33, ADR 0022). The value itself is
// never stored.
type RegToken struct {
	ID                  int64
	Kind                string // KindToken or KindRobot; "" creates a token
	Name                string
	AllowedPools        []string
	AllowedEnvironments []string // project/environment
	AutoCreate          bool
	StartDisabled       bool
	ExpiresAt           time.Time // zero for a robot, which never expires
	MaxUses             *int      // nil: unlimited
	Uses                int
	LastUsedAt          *time.Time
	RotatedAt           *time.Time
	RevokedAt           *time.Time
	CreatedBy           *int64
	CreatedByName       string // the creator's username, "" when there is none
	CreatedAt           time.Time
}

// regTokenCols reads a registration_tokens row t and its creator u, joined by regTokenUser.
const regTokenCols = `t.id, t.kind, t.name, t.allowed_pools, t.allowed_environments, t.auto_create, t.start_disabled,
	t.expires_at, t.max_uses, t.uses, t.last_used_at, t.rotated_at, t.revoked_at, t.created_by, coalesce(u.username, ''),
	t.created_at`

const regTokenUser = " LEFT JOIN users u ON u.id = t.created_by"

func scanRegToken(row pgx.Row) (RegToken, error) {
	var t RegToken
	var expires *time.Time
	err := row.Scan(&t.ID, &t.Kind, &t.Name, &t.AllowedPools, &t.AllowedEnvironments, &t.AutoCreate, &t.StartDisabled,
		&expires, &t.MaxUses, &t.Uses, &t.LastUsedAt, &t.RotatedAt, &t.RevokedAt, &t.CreatedBy, &t.CreatedByName, &t.CreatedAt)
	if expires != nil {
		t.ExpiresAt = *expires
	}
	return t, err
}

// CreateRegToken stores t, keyed by the SHA-256 of its value. ID, Uses, LastUsedAt, RotatedAt,
// RevokedAt, CreatedByName and CreatedAt are ignored.
func CreateRegToken(ctx context.Context, db DB, t RegToken, hash []byte) (RegToken, error) {
	var expires *time.Time
	if !t.ExpiresAt.IsZero() {
		expires = &t.ExpiresAt
	}
	return scanRegToken(db.QueryRow(ctx, `WITH t AS (INSERT INTO registration_tokens (kind, name, token_hash, allowed_pools,
			allowed_environments, auto_create, start_disabled, expires_at, max_uses, created_by)
		VALUES (coalesce(nullif($1, ''), 'token'), $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING *)
		SELECT `+regTokenCols+" FROM t"+regTokenUser,
		t.Kind, t.Name, hash, t.AllowedPools, t.AllowedEnvironments, t.AutoCreate, t.StartDisabled, expires, t.MaxUses, t.CreatedBy))
}

// RegTokenByID returns the token or robot id of kind, or ErrNotFound.
func RegTokenByID(ctx context.Context, db DB, id int64, kind string) (RegToken, error) {
	t, err := scanRegToken(db.QueryRow(ctx, "SELECT "+regTokenCols+" FROM registration_tokens t"+regTokenUser+
		" WHERE t.id = $1 AND t.kind = $2", id, kind))
	return t, one(err)
}

// ListRegTokens returns up to limit tokens or robots of kind with an id above after, in id order,
// revoked and expired ones included. A non-nil owner keeps only the ones that user created (plan
// R18).
func ListRegTokens(ctx context.Context, db DB, kind string, owner *int64, after int64, limit int) ([]RegToken, error) {
	rows, err := db.Query(ctx, "SELECT "+regTokenCols+" FROM registration_tokens t"+regTokenUser+
		" WHERE t.kind = $1 AND ($2::bigint IS NULL OR "+OwnedRegTokenSQL("t", "$2")+") AND t.id > $3 ORDER BY t.id LIMIT $4",
		kind, owner, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (RegToken, error) { return scanRegToken(r) })
}

// RevokeRegToken revokes token id; revoking it again keeps the first time.
func RevokeRegToken(ctx context.Context, db DB, id int64) error {
	return affected(db.Exec(ctx, "UPDATE registration_tokens SET revoked_at = coalesce(revoked_at, now()) WHERE id = $1", id))
}

// ErrNotExtended is RenewRegToken refusing an expiry that is not later than the token's own.
var ErrNotExtended = errors.New("renewal does not extend the token")

// RenewRegToken sets the expiry of token id to expires and returns the token as the list shows it.
// It touches nothing else and refuses a revoked token or a robot with ErrNotFound, so a revoke that
// commits between the caller's read and this update is reported, not overwritten (ADR 0025). The
// update itself holds expires_at < expires, so a shorter renewal that commits later can never
// shrink a longer one: it gets ErrNotExtended. A token with no expiry takes any expiry.
// shortcut: renewal keeps the use count, so a used-up token stays used up, never resets uses,
// when operators ask for a reset on renewal (TD-116).
func RenewRegToken(ctx context.Context, db DB, id int64, expires time.Time) (RegToken, error) {
	t, err := scanRegToken(db.QueryRow(ctx, `WITH t AS (UPDATE registration_tokens SET expires_at = $2
			WHERE id = $1 AND kind = 'token' AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at < $2) RETURNING *)
		SELECT `+regTokenCols+" FROM t"+regTokenUser, id, expires))
	if errors.Is(err, pgx.ErrNoRows) {
		var live bool
		if db.QueryRow(ctx, "SELECT true FROM registration_tokens WHERE id = $1 AND kind = 'token' AND revoked_at IS NULL", id).Scan(&live) == nil {
			return RegToken{}, ErrNotExtended
		}
	}
	return t, one(err)
}

// RotateRobot replaces robot id's value hash, so the old value stops at once, and returns the
// robot (plan R36).
func RotateRobot(ctx context.Context, db DB, id int64, hash []byte) (RegToken, error) {
	if err := affected(db.Exec(ctx, "UPDATE registration_tokens SET token_hash = $2, rotated_at = now() WHERE id = $1 AND kind = 'robot'",
		id, hash)); err != nil {
		return RegToken{}, err
	}
	return RegTokenByID(ctx, db, id, KindRobot)
}

// EditRobot sets the name, pools, environments, startDisabled and maxUses of robot id from t and
// returns the robot. It refuses a revoked robot with ErrNotFound, so a revoke that commits between
// the caller's read and this update is not undone. Agents the robot registered keep their pool.
func EditRobot(ctx context.Context, db DB, id int64, t RegToken) (RegToken, error) {
	if err := affected(db.Exec(ctx, `UPDATE registration_tokens SET name = $2, allowed_pools = $3, allowed_environments = $4,
		start_disabled = $5, max_uses = $6 WHERE id = $1 AND kind = 'robot' AND revoked_at IS NULL`,
		id, t.Name, t.AllowedPools, t.AllowedEnvironments, t.StartDisabled, t.MaxUses)); err != nil {
		return RegToken{}, err
	}
	return RegTokenByID(ctx, db, id, KindRobot)
}

// MissingTarget returns the first of pools and environments (project/environment) that does not
// exist, as `pool "name"` or `environment "project/name"`, or "" when all exist (ADR 0022, Robot
// tokens).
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
