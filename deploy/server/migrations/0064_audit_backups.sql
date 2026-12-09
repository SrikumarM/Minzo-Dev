-- SPDX-License-Identifier: Apache-2.0
--
-- Audit log backups: a backup job is now of one kind. 'database' is the pg_dump backup it always was;
-- 'audit' exports the audit log incrementally, each run writing only the sealed rows added since the
-- job's last successful run into a file of its own. audit_from_seq and audit_to_seq record the chain
-- sequences a run's file holds, so the next run starts after the highest one the job has stored.

SET LOCAL lock_timeout = '10s';

ALTER TABLE backup_jobs ADD COLUMN kind text NOT NULL DEFAULT 'database' CHECK (kind IN ('database', 'audit'));

ALTER TABLE backup_runs
	ADD COLUMN audit_from_seq bigint,
	ADD COLUMN audit_to_seq   bigint,
	ADD CONSTRAINT backup_runs_audit_range_check CHECK ((audit_from_seq IS NULL) = (audit_to_seq IS NULL)
		AND audit_from_seq >= 1 AND audit_to_seq >= audit_from_seq);
