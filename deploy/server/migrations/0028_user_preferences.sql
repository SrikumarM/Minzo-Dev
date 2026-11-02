-- SPDX-License-Identifier: Apache-2.0
--
-- A user's own preferences (theme, time format, log view, landing page and so on) as one JSON
-- document, written and read only through /api/me/preferences. A user without a row has the
-- defaults the API fills in, so there is nothing to backfill.
CREATE TABLE user_preferences (
	user_id    bigint      PRIMARY KEY REFERENCES users ON DELETE CASCADE,
	data       jsonb       NOT NULL,
	updated_at timestamptz NOT NULL DEFAULT now()
);
