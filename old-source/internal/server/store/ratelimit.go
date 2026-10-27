// SPDX-License-Identifier: Apache-2.0

package store

import "context"

// RecordAttempt counts one login attempt against key and returns the count in the current
// one-minute window, which starts with the first attempt after the previous window ended. Every
// replica counts in the same row.
func RecordAttempt(ctx context.Context, db DB, key string) (int, error) {
	var n int
	err := db.QueryRow(ctx, `INSERT INTO login_attempts AS a (key, window_start, count) VALUES ($1, now(), 1)
		ON CONFLICT (key) DO UPDATE SET
			window_start = CASE WHEN a.window_start <= now() - interval '1 minute' THEN now() ELSE a.window_start END,
			count = CASE WHEN a.window_start <= now() - interval '1 minute' THEN 1 ELSE a.count + 1 END
		RETURNING count`, key).Scan(&n)
	return n, err
}
