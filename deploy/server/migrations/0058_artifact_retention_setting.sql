-- SPDX-License-Identifier: Apache-2.0
--
-- Make the artifact-retention window and the kept-runs count admin settings instead of the
-- env-var-only MZ_ARTIFACT_RETENTION_DAYS and MZ_ARTIFACT_KEEP_RUNS (rebrand). The one-row
-- log_retention table of 0056 becomes retention_settings and gains the two artifact columns, so
-- every housekeeping knob lives in one place. Each column is nullable: a NULL means "not set", and
-- the server falls back to a built-in default (30 days, 10 runs) — there is no artifact env var any
-- more. The artifact pruner reads these each pass, so a change takes effect within a tick.
SET LOCAL lock_timeout = '10s';

ALTER TABLE log_retention RENAME TO retention_settings;
ALTER TABLE retention_settings ALTER COLUMN days DROP NOT NULL;
ALTER TABLE retention_settings
	ADD COLUMN artifact_days      integer CHECK (artifact_days >= 0),
	ADD COLUMN artifact_keep_runs integer CHECK (artifact_keep_runs >= 0);
