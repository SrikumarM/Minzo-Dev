-- SPDX-License-Identifier: Apache-2.0
-- The drift of a user's authenticator clock, measured by a resync (ADR 0051).
--
-- offset_steps is how many 30-second steps the device runs ahead (positive) or behind (negative);
-- a code is checked at now plus the offset, one step either way. The bound matches the resync's
-- search window of 10 minutes. ADD COLUMN with a constant default does not rewrite the table; the
-- check's scan covers one row per enrolled user, so it takes no time.
-- Forward only: once applied, an older server refuses to start.
ALTER TABLE user_mfa
	ADD COLUMN offset_steps integer NOT NULL DEFAULT 0 CHECK (offset_steps BETWEEN -20 AND 20);
