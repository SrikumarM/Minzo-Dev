// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// EmailSettings is the one-row outgoing-email (SMTP) config (migration 0060). PasswordEnc is the
// sealed password, empty when authentication is off; the store never seals or opens it. Host ""
// means email is not configured.
type EmailSettings struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	TLS         string `json:"tls"`
	From        string `json:"from"`
	Username    string `json:"username"`
	PasswordEnc []byte `json:"-"`
	// Initialized is true once the row has been written, so the one-time env import never runs again.
	Initialized bool `json:"-"`
}

// GetEmailSettings returns the single email-settings row.
func GetEmailSettings(ctx context.Context, db DB) (EmailSettings, error) {
	var s EmailSettings
	err := db.QueryRow(ctx, `SELECT host, port, tls, mail_from, username, password_enc, initialized FROM email_settings WHERE id`).
		Scan(&s.Host, &s.Port, &s.TLS, &s.From, &s.Username, &s.PasswordEnc, &s.Initialized)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, ErrNotFound
	}
	return s, err
}

// UpdateEmailSettings writes the non-secret fields and marks the row initialized, so a later startup
// never re-imports the environment over an admin's change (even one that turns email off). It does
// not touch the password; SetEmailPassword does, so leaving the password blank in the UI keeps the
// stored one. byUser 0 records no user.
func UpdateEmailSettings(ctx context.Context, db DB, s EmailSettings, byUser int64) error {
	tag, err := db.Exec(ctx, `UPDATE email_settings SET host = $1, port = $2, tls = $3, mail_from = $4, username = $5,
		initialized = true, updated_at = now(), updated_by_user_id = NULLIF($6, 0) WHERE id`,
		s.Host, s.Port, s.TLS, s.From, s.Username, byUser)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// InitEmailSettingsFromEnv does the one-time import of the MZ_SMTP_* environment values: it writes
// the fields and the sealed password (enc nil for none) and marks the row initialized, but only
// while it is not already initialized. It returns whether it imported, so a restart, a human save,
// or a second replica starting at the same time never overwrites a change. enc is sealed by the
// caller.
func InitEmailSettingsFromEnv(ctx context.Context, db DB, s EmailSettings, enc []byte) (bool, error) {
	tag, err := db.Exec(ctx, `UPDATE email_settings SET host = $1, port = $2, tls = $3, mail_from = $4, username = $5,
		password_enc = $6, initialized = true, updated_at = now() WHERE id AND NOT initialized`,
		s.Host, s.Port, s.TLS, s.From, s.Username, enc)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// SetEmailPassword stores the sealed password, or clears it when enc is nil.
func SetEmailPassword(ctx context.Context, db DB, enc []byte, byUser int64) error {
	tag, err := db.Exec(ctx, `UPDATE email_settings SET password_enc = $1, updated_at = now(), updated_by_user_id = NULLIF($2, 0) WHERE id`, enc, byUser)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
