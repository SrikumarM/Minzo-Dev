-- SPDX-License-Identifier: Apache-2.0
--
-- Make the log-retention window an admin setting instead of the env-var-only MZ_LOG_RETENTION_DAYS
-- (rebrand). The log retention purger trims the log lines of finished dispatches older than this
-- many days; 0 keeps them for ever. One row, like rbac_state and audit_chain_state. No seed row:
-- until an admin sets it, the purger falls back to MZ_LOG_RETENTION_DAYS, so the behaviour of an
-- install that only set the env var does not change.
SET LOCAL lock_timeout = '10s';

CREATE TABLE log_retention (
	one                boolean     PRIMARY KEY DEFAULT true CHECK (one),
	days               integer     NOT NULL CHECK (days >= 0),
	updated_by_user_id bigint      REFERENCES users ON DELETE SET NULL,
	updated_at         timestamptz NOT NULL DEFAULT now()
);
