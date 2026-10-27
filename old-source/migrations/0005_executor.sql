-- SPDX-License-Identifier: Apache-2.0
--
-- Milestone M8: what an agent reports while it runs a dispatch (step records, log lines and secret
-- variables), and the dispatch columns behind the requeue cap, the log line cap and log
-- retention. ADR 0016 records the design; docs/api/agent-protocol.md describes the routes.
-- Forward only: once applied, an older server refuses to start, so servers upgrade before agents.

-- One step record per dispatch and step seq. status is running or completed; result is set once
-- completed. A completed record is never turned back into a running one.
CREATE TABLE timeline (
	dispatch_id bigint      NOT NULL REFERENCES dispatches ON DELETE CASCADE,
	seq         integer     NOT NULL,
	name        text        NOT NULL,
	status      text        NOT NULL CHECK (status IN ('running', 'completed')),
	result      text        CHECK (result IN ('Succeeded', 'SucceededWithIssues', 'Failed', 'Canceled', 'Skipped')),
	started_at  timestamptz,
	finished_at timestamptz,
	issues      jsonb       NOT NULL DEFAULT '[]',
	PRIMARY KEY (dispatch_id, seq)
);

-- One row per masked log line, numbered from 1 per step. A resent line is not inserted again.
CREATE TABLE log_lines (
	dispatch_id bigint      NOT NULL REFERENCES dispatches ON DELETE CASCADE,
	step_seq    integer     NOT NULL,
	line_no     integer     NOT NULL,
	ts          timestamptz NOT NULL,
	text        text        NOT NULL,
	PRIMARY KEY (dispatch_id, step_seq, line_no)
);

-- The secret variables a dispatch's steps set, sealed with purpose runVariable.value. name is
-- lower-cased, so case variants of one name are one row; step_name is '' for a step without a
-- name. run_id is copied from the dispatch.
CREATE TABLE run_variables (
	dispatch_id bigint  NOT NULL REFERENCES dispatches ON DELETE CASCADE,
	step_name   text    NOT NULL,
	name        text    NOT NULL,
	run_id      bigint  REFERENCES runs,
	is_output   boolean NOT NULL,
	sealed      bytea   NOT NULL,
	PRIMARY KEY (dispatch_id, step_name, name)
);
CREATE INDEX run_variables_run_idx ON run_variables (run_id) WHERE run_id IS NOT NULL;

-- requeues counts the lost claims of a dispatch put back in the queue; the fourth loss fails it.
-- log_line_count counts its stored log lines, for the 1,000,000-line cap. logs_purged_at is when
-- retention deleted its log lines and variables; retention reads the finished dispatches not
-- purged yet by age.
ALTER TABLE dispatches
	ADD COLUMN requeues       integer     NOT NULL DEFAULT 0,
	ADD COLUMN log_line_count integer     NOT NULL DEFAULT 0,
	ADD COLUMN logs_purged_at timestamptz;
CREATE INDEX dispatches_unpurged_idx ON dispatches (finished_at)
	WHERE finished_at IS NOT NULL AND logs_purged_at IS NULL;
