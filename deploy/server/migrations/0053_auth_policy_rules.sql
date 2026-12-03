-- SPDX-License-Identifier: Apache-2.0
--
-- More sign-in policy rules (rebrand): password complexity, account lockout after repeated failed
-- password sign-ins, and the per-user counters lockout needs. These extend the sign-in policy of
-- ADR 0057.
--
-- ADR 0057 said none of its settings could be switched off. Two of these can, so that an upgrade
-- changes nothing: the require-character toggles default off, and lockout is off while
-- lockout_threshold is 0. Every other default reproduces the behaviour before this migration
-- (password_max_length is the 256 checkPassword has always enforced), so TestAuthDefaultsMatchMigration
-- holds. The API refuses the same ranges with a 400 and a message; these CHECKs are the backstop.

ALTER TABLE auth_settings
	-- Longest password allowed. 256 is the cap checkPassword has always enforced.
	ADD COLUMN password_max_length     int NOT NULL DEFAULT 256
		CHECK (password_max_length BETWEEN 16 AND 256),
	-- Fewest distinct characters a password must contain; 1 turns the check off.
	ADD COLUMN password_min_unique     int NOT NULL DEFAULT 1
		CHECK (password_min_unique BETWEEN 1 AND 64),
	-- Character classes a password must include, each off by default so an upgrade changes nothing.
	ADD COLUMN password_require_upper  boolean NOT NULL DEFAULT false,
	ADD COLUMN password_require_lower  boolean NOT NULL DEFAULT false,
	ADD COLUMN password_require_digit  boolean NOT NULL DEFAULT false,
	ADD COLUMN password_require_symbol boolean NOT NULL DEFAULT false,
	-- Lock an account after this many consecutive failed password sign-ins; 0 turns lockout off.
	ADD COLUMN lockout_threshold       int NOT NULL DEFAULT 0
		CHECK (lockout_threshold BETWEEN 0 AND 100),
	-- How long a locked account stays locked, in minutes.
	ADD COLUMN lockout_minutes         int NOT NULL DEFAULT 15
		CHECK (lockout_minutes BETWEEN 1 AND 10080),
	-- The shortest allowed password must not be longer than the longest.
	ADD CONSTRAINT auth_settings_password_len_check CHECK (password_min_length <= password_max_length);

-- Per-user lockout counters (used only when lockout_threshold > 0). failed_logins counts consecutive
-- failed password sign-ins since the last success or reset; locked_until, when in the future, refuses
-- a password sign-in. Both are reset on a correct password, an admin password reset and an enable.
-- Single sign-on and MFA-code failures never touch them: the password step is the only thing that does.
ALTER TABLE users
	ADD COLUMN failed_logins int NOT NULL DEFAULT 0,
	ADD COLUMN locked_until  timestamptz;
