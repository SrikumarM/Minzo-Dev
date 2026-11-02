// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
)

// UserPreferences returns the stored preferences document of user id, or nil when there is none.
func UserPreferences(ctx context.Context, db DB, id int64) (json.RawMessage, error) {
	var data json.RawMessage
	err := db.QueryRow(ctx, "SELECT data FROM user_preferences WHERE user_id = $1", id).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return data, err
}

// SetUserPreferences replaces the preferences document of user id.
func SetUserPreferences(ctx context.Context, db DB, id int64, data json.RawMessage) error {
	_, err := db.Exec(ctx, `INSERT INTO user_preferences (user_id, data) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET data = excluded.data, updated_at = now()`, id, data)
	return err
}
