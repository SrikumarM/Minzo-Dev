-- SPDX-License-Identifier: Apache-2.0
--
-- The sign-in policy (ADR 0057). Values that were constants in the server binary become columns on
-- the one-row auth_settings table, so an administrator can change them on Administration >
-- Sign-in > Policy without a restart.
--
-- Every default is the value the code enforced before this migration, so an upgrade changes
-- nothing. session_idle_minutes defaults to 720, which is the MZ_SESSION_TTL default of 12h; a
-- server whose MZ_SESSION_TTL differs writes its own value into this row once, the first time it
-- starts with this migration applied, after which the database value wins
-- (docs/configuration.md).
--
-- Each column carries the CHECK that is its floor. The floors are the point of the feature: the
-- settings replace constants that could not be weakened, so a holder of auth.manage may move a
-- value within its range but may not widen it without limit and may not switch an expiry off.
-- The API refuses the same ranges with a 400 and a message; these CHECKs are the backstop for any
-- other writer.

ALTER TABLE auth_settings
	-- Minimum length of a password a user chooses. 12 is the floor the server has always enforced.
	ADD COLUMN password_min_length      int NOT NULL DEFAULT 12
		CHECK (password_min_length BETWEEN 12 AND 128),
	-- Idle timeout of a UI session, in minutes. At least 5 minutes and at most 7 days: a session
	-- cannot be made to never idle out.
	ADD COLUMN session_idle_minutes     int NOT NULL DEFAULT 720
		CHECK (session_idle_minutes BETWEEN 5 AND 10080),
	-- How long a session lasts after login however active it is, in hours. At most 30 days: a
	-- credential that outlives a month is not a session.
	ADD COLUMN session_absolute_hours   int NOT NULL DEFAULT 168
		CHECK (session_absolute_hours BETWEEN 1 AND 720),
	-- Default and maximum lifetime of an API token and a registration token, in days.
	ADD COLUMN token_default_days       int NOT NULL DEFAULT 90
		CHECK (token_default_days BETWEEN 1 AND 365),
	ADD COLUMN token_max_days           int NOT NULL DEFAULT 365
		CHECK (token_max_days BETWEEN 1 AND 365),
	-- Login attempts a minute, counted as rbac.md says: one address, one username from one
	-- address, one username from everywhere. Capped well under a brute-force rate.
	ADD COLUMN login_limit_address      int NOT NULL DEFAULT 5
		CHECK (login_limit_address BETWEEN 1 AND 100),
	ADD COLUMN login_limit_user_address int NOT NULL DEFAULT 5
		CHECK (login_limit_user_address BETWEEN 1 AND 100),
	ADD COLUMN login_limit_user         int NOT NULL DEFAULT 50
		CHECK (login_limit_user BETWEEN 1 AND 1000),
	-- A default longer than the maximum would make every token creation fail.
	ADD CONSTRAINT auth_settings_token_days_check CHECK (token_default_days <= token_max_days);
