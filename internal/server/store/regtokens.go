// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// RegToken describes a registration token. The value itself is never stored.
type RegToken struct {
	ID                  int64
	Name                string
	AllowedPools        []string
	AllowedEnvironments []string // project/environment
	AutoCreate          bool
	StartDisabled       bool
	ExpiresAt           time.Time
	MaxUses             *int // nil: unlimited
	Uses                int
	RevokedAt           *time.Time
	CreatedBy           *int64
	CreatedAt           time.Time
}

const regTokenCols = `id, name, allowed_pools, allowed_environments, auto_create, start_disabled, expires_at,
	max_uses, uses, revoked_at, created_by, created_at`

func scanRegToken(row pgx.Row) (RegToken, error) {
	var t RegToken
	err := row.Scan(&t.ID, &t.Name, &t.AllowedPools, &t.AllowedEnvironments, &t.AutoCreate, &t.StartDisabled,
		&t.ExpiresAt, &t.MaxUses, &t.Uses, &t.RevokedAt, &t.CreatedBy, &t.CreatedAt)
	return t, err
}

// CreateRegToken stores t, keyed by the SHA-256 of its value. ID, Uses, RevokedAt and CreatedAt
// are ignored.
func CreateRegToken(ctx context.Context, db DB, t RegToken, hash []byte) (RegToken, error) {
	return scanRegToken(db.QueryRow(ctx, `INSERT INTO registration_tokens (name, token_hash, allowed_pools,
			allowed_environments, auto_create, start_disabled, expires_at, max_uses, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING `+regTokenCols,
		t.Name, hash, t.AllowedPools, t.AllowedEnvironments, t.AutoCreate, t.StartDisabled, t.ExpiresAt, t.MaxUses, t.CreatedBy))
}

// ListRegTokens returns up to limit tokens with an id above after, in id order, revoked and
// expired ones included.
func ListRegTokens(ctx context.Context, db DB, after int64, limit int) ([]RegToken, error) {
	rows, err := db.Query(ctx, "SELECT "+regTokenCols+" FROM registration_tokens WHERE id > $1 ORDER BY id LIMIT $2", after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ts []RegToken
	for rows.Next() {
		t, err := scanRegToken(rows)
		if err != nil {
			return nil, err
		}
		ts = append(ts, t)
	}
	return ts, rows.Err()
}

// RevokeRegToken revokes token id; revoking it again keeps the first time.
func RevokeRegToken(ctx context.Context, db DB, id int64) error {
	return affected(db.Exec(ctx, "UPDATE registration_tokens SET revoked_at = coalesce(revoked_at, now()) WHERE id = $1", id))
}
