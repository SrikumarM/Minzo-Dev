-- SPDX-License-Identifier: Apache-2.0
--
-- A one-time password stops working some hours after it is made. The default repeats
-- store.AuthDefaults, and the range repeats store.AuthRanges.

SET LOCAL lock_timeout = '10s';

ALTER TABLE auth_settings ADD COLUMN one_time_password_hours int NOT NULL DEFAULT 72
	CHECK (one_time_password_hours BETWEEN 1 AND 720);

-- NULL: the password is not a one-time password, or an older server made it, and it does not expire.
ALTER TABLE users ADD COLUMN otp_expires_at timestamptz;

-- The one-time passwords out there get the full time from the upgrade, not from when they were made.
UPDATE users SET otp_expires_at = now() + interval '72 hours' WHERE must_change_password AND deleted_at IS NULL;

-- Someone who already came in through single sign-on does not need theirs, as at a sign-in from now
-- on (store.CreateSSOSession). A reset ends every session, so a live one is newer than the password.
WITH u AS (
	UPDATE users SET password_hash = '', must_change_password = false, otp_expires_at = NULL, updated_at = now()
	WHERE must_change_password AND id IN (SELECT user_id FROM sessions WHERE via = 'oidc' AND expires_at > now())
	RETURNING id)
DELETE FROM sessions WHERE via = 'password' AND user_id IN (SELECT id FROM u);
