// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Token describes an API token. The value itself is never stored.
type Token struct {
	ID         int64
	UserID     int64
	Name       string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastUsedAt *time.Time
}

const tokenCols = "id, user_id, name, created_at, expires_at, last_used_at"

func scanToken(row pgx.Row) (Token, error) {
	var t Token
	err := row.Scan(&t.ID, &t.UserID, &t.Name, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt)
	return t, err
}

// CreateToken stores a token for user, keyed by the SHA-256 of its value, expiring after days.
func CreateToken(ctx context.Context, db DB, userID int64, name string, hash []byte, days int) (Token, error) {
	t, err := scanToken(db.QueryRow(ctx, `INSERT INTO api_tokens (user_id, name, token_hash, expires_at)
		VALUES ($1, $2, $3, now() + $4::int * interval '1 day') RETURNING `+tokenCols, userID, name, hash, days))
	return t, conflict(err)
}

// TokenUser returns the enabled user owning the unexpired token with hash, and the token's id.
// A use more than a minute after the last recorded one is recorded in the same statement. A
// missing, expired or disabled token returns ErrNotFound.
func TokenUser(ctx context.Context, db DB, hash []byte) (User, int64, error) {
	var id int64
	u, err := scanUser(db.QueryRow(ctx, `WITH t AS (
			SELECT t.id, t.user_id FROM api_tokens t JOIN users u ON u.id = t.user_id
			WHERE t.token_hash = $1 AND NOT u.disabled AND t.expires_at > now()),
		touch AS (UPDATE api_tokens SET last_used_at = now()
			WHERE id IN (SELECT id FROM t) AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute'))
		SELECT `+userCols+`, t.id FROM t JOIN users u ON u.id = t.user_id`, hash), &id)
	return u, id, one(err)
}

// ListTokens returns a user's tokens, newest first, expired ones included.
func ListTokens(ctx context.Context, db DB, userID int64) ([]Token, error) {
	rows, err := db.Query(ctx, "SELECT "+tokenCols+" FROM api_tokens WHERE user_id = $1 ORDER BY id DESC", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ts []Token
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		ts = append(ts, t)
	}
	return ts, rows.Err()
}

// DeleteToken revokes the token id owned by userID; any other token returns ErrNotFound.
func DeleteToken(ctx context.Context, db DB, userID, id int64) error {
	return affected(db.Exec(ctx, "DELETE FROM api_tokens WHERE user_id = $1 AND id = $2", userID, id))
}
