// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// CreateSession stores a session for user, keyed by the SHA-256 of its cookie value.
func CreateSession(ctx context.Context, db DB, userID int64, hash []byte) error {
	return createSession(ctx, db, userID, hash, "password")
}

// CreateSSOSession stores a session started through an OpenID Connect provider (ADR 0048); the
// local second factor is not asked of it. A one-time password still waiting to be replaced is
// removed, because the person does not need it: the account has no local password then, and a
// session that began with the one-time password ends, so it cannot go on without choosing one.
func CreateSSOSession(ctx context.Context, tx pgx.Tx, userID int64, hash []byte) error {
	if err := lockUser(ctx, tx, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `WITH u AS (UPDATE users SET password_hash = '', must_change_password = false, otp_expires_at = NULL, updated_at = now()
			WHERE id = $1 AND must_change_password RETURNING id)
		DELETE FROM sessions WHERE via = 'password' AND user_id IN (SELECT id FROM u)`, userID); err != nil {
		return err
	}
	return createSession(ctx, tx, userID, hash, "oidc")
}

// createSession reads the absolute lifetime from the sign-in policy in the same statement
// (ADR 0057), so every replica stamps the current value on a new session with no cache to go
// stale and no extra round trip. It also records the sign-in on the user.
func createSession(ctx context.Context, db DB, userID int64, hash []byte, via string) error {
	_, err := db.Exec(ctx, `WITH u AS (UPDATE users SET last_login_at = now(), last_login_via = $3 WHERE id = $2)
		INSERT INTO sessions (id_hash, user_id, expires_at, via)
		VALUES ($1, $2, now() + (SELECT session_absolute_hours FROM auth_settings) * interval '1 hour', $3)`, hash, userID, via)
	return err
}

// SessionUser returns the enabled user owning the session with hash, when the session is
// younger than its absolute lifetime and was used within idle. Expiry is decided by the
// database clock, so every replica agrees. A use more than a minute after the last recorded one
// is recorded in the same statement. A missing, expired or disabled session returns ErrNotFound.
func SessionUser(ctx context.Context, db DB, hash []byte, idle time.Duration) (User, error) {
	var via string
	u, err := scanUser(db.QueryRow(ctx, `WITH s AS (
			SELECT s.id_hash, s.user_id, s.via FROM sessions s JOIN users u ON u.id = s.user_id
			WHERE s.id_hash = $1 AND NOT u.disabled AND s.expires_at > now()
				AND s.last_seen_at > now() - $2::bigint * interval '1 second'),
		touch AS (UPDATE sessions SET last_seen_at = now()
			WHERE id_hash IN (SELECT id_hash FROM s) AND last_seen_at < now() - interval '1 minute')
		SELECT `+userCols+`, s.via FROM s JOIN users u ON u.id = s.user_id`, hash, int64(idle/time.Second)), &via)
	u.SessionVia = via
	return u, one(err)
}

// DeleteSession ends one session. A missing session is not an error.
func DeleteSession(ctx context.Context, db DB, hash []byte) error {
	_, err := db.Exec(ctx, "DELETE FROM sessions WHERE id_hash = $1", hash)
	return err
}

// DeleteSessions ends every session of a user except the one with hash except (nil ends all).
func DeleteSessions(ctx context.Context, db DB, userID int64, except []byte) error {
	_, err := db.Exec(ctx, "DELETE FROM sessions WHERE user_id = $1 AND id_hash IS DISTINCT FROM $2", userID, except)
	return err
}

// DeleteExpired removes sessions past their lifetime or idle for longer than idle, login-attempt
// rows older than an hour, webhook delivery ids older than the 10-minute replay window (R16),
// processed trigger events older than 30 days and git status outbox rows delivered more than 30
// days ago. The server runs it every few minutes.
func DeleteExpired(ctx context.Context, db DB, idle time.Duration) error {
	_, err := db.Exec(ctx, `WITH a AS (DELETE FROM login_attempts WHERE window_start < now() - interval '1 hour'),
		d AS (DELETE FROM webhook_deliveries WHERE received_at < now() - interval '10 minutes'),
		e AS (DELETE FROM trigger_events WHERE processed_at < now() - interval '30 days'),
		o AS (DELETE FROM git_status_outbox WHERE delivered_version >= state_version AND updated_at < now() - interval '30 days')
		DELETE FROM sessions WHERE expires_at <= now() OR last_seen_at <= now() - $1::bigint * interval '1 second'`,
		int64(idle/time.Second))
	return err
}
