// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"
)

// SetupToken is the first-run setup token an install with no administrator is claimed with
// (ADR 0062). Only Hash is stored, so the value cannot be read back out of the database.
type SetupToken struct {
	ID        int64
	Hash      []byte
	ExpiresAt time.Time
}

// LiveSetupToken returns the newest setup token that is neither used nor expired, or ErrNotFound.
func LiveSetupToken(ctx context.Context, db DB) (SetupToken, error) {
	var t SetupToken
	err := db.QueryRow(ctx, `SELECT id, token_hash, expires_at FROM setup_token
		WHERE used_at IS NULL AND expires_at > now() ORDER BY id DESC LIMIT 1`).Scan(&t.ID, &t.Hash, &t.ExpiresAt)
	return t, one(err)
}

// CreateSetupToken stores the hash of a new setup token, valid until expires. Callers hold
// LockBootstrap, so two servers starting together mint one token between them.
func CreateSetupToken(ctx context.Context, db DB, hash []byte, expires time.Time) (SetupToken, error) {
	t := SetupToken{Hash: hash, ExpiresAt: expires}
	err := db.QueryRow(ctx, "INSERT INTO setup_token (token_hash, expires_at) VALUES ($1, $2) RETURNING id",
		hash, expires).Scan(&t.ID)
	return t, err
}

// UseSetupToken marks the token claimed, so it works once. ErrNotFound: it was claimed or expired
// since it was read, which only a caller outside LockBootstrap can see.
func UseSetupToken(ctx context.Context, db DB, id int64) error {
	return affected(db.Exec(ctx, "UPDATE setup_token SET used_at = now() WHERE id = $1 AND used_at IS NULL AND expires_at > now()", id))
}

// ExpireSetupTokens expires every unclaimed token, so the next mint replaces rather than reuses
// (minzo-server setup-token --rotate). The rows stay as history.
func ExpireSetupTokens(ctx context.Context, db DB) error {
	_, err := db.Exec(ctx, "UPDATE setup_token SET expires_at = now() WHERE used_at IS NULL AND expires_at > now()")
	return err
}
