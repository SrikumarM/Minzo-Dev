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
