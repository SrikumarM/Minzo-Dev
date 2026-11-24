-- SPDX-License-Identifier: Apache-2.0
-- Lock a confirmed second factor after repeated wrong TOTP codes on the sign-in path (F7).
--
-- failed_attempts counts wrong 6-digit codes on POST /api/auth/mfa; it grows only on attempts that
-- are not already locked out, a right code clears it (store.UseStep), and an admin mfa-reset (which
-- deletes the row) or a re-enrolment (StartMFA) clears it. locked_until is when the account may try
-- a code again; while it is in the future every code attempt is refused with 429 before the code is
-- checked. The lock covers only the single 6-digit code: recovery codes are 80-bit and are neither
-- counted nor locked, so a user always keeps a way in, and a resync needs two consecutive valid
-- codes and stays on the per-minute limit alone.
--
-- ADD COLUMN with a constant default does not rewrite the table; both columns are one row per
-- enrolled user. Forward only: once applied, an older server refuses to start.
ALTER TABLE user_mfa
	ADD COLUMN failed_attempts integer NOT NULL DEFAULT 0,
	ADD COLUMN locked_until    timestamptz;
