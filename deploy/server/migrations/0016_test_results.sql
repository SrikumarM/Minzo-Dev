-- SPDX-License-Identifier: Apache-2.0
--
-- Batch T2-5 after v1: the test runs and coverage summaries the task steps of a job publish, for
-- the run page's Tests tab. ADR 0028 records the batch; docs/api/agent-protocol.md describes the
-- route that writes them and docs/api/rest.md the routes that read them.
-- Forward only: once applied, an older server refuses to start, so servers upgrade before agents.

-- One test run: its totals and its first 50 failed cases as a JSON array of {name, class,
-- message, stack, durationMs}. key is the agent's own, so a resent report is stored once. The rows
-- go with their dispatch's logs when log retention purges it.
CREATE TABLE test_runs (
	id            bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	dispatch_id   bigint      NOT NULL REFERENCES dispatches ON DELETE CASCADE,
	key           text        NOT NULL,
	step_seq      integer     NOT NULL,
	title         text        NOT NULL,
	format        text        NOT NULL,
	platform      text        NOT NULL DEFAULT '',
	configuration text        NOT NULL DEFAULT '',
	passed        integer     NOT NULL CHECK (passed >= 0),
	failed        integer     NOT NULL CHECK (failed >= 0),
	skipped       integer     NOT NULL CHECK (skipped >= 0),
	duration_ms   bigint      NOT NULL CHECK (duration_ms >= 0),
	artifact      text        NOT NULL DEFAULT '',
	failures      jsonb       NOT NULL DEFAULT '[]',
	created_at    timestamptz NOT NULL DEFAULT now(),
	UNIQUE (dispatch_id, key)
);

-- One coverage summary: the summed line and branch counts of the reports one step read.
CREATE TABLE test_coverage (
	id               bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	dispatch_id      bigint      NOT NULL REFERENCES dispatches ON DELETE CASCADE,
	key              text        NOT NULL,
	step_seq         integer     NOT NULL,
	format           text        NOT NULL,
	files            integer     NOT NULL CHECK (files >= 0),
	lines_covered    bigint      NOT NULL CHECK (lines_covered BETWEEN 0 AND lines_total),
	lines_total      bigint      NOT NULL,
	branches_covered bigint      NOT NULL CHECK (branches_covered BETWEEN 0 AND branches_total),
	branches_total   bigint      NOT NULL,
	artifact         text        NOT NULL DEFAULT '',
	created_at       timestamptz NOT NULL DEFAULT now(),
	UNIQUE (dispatch_id, key)
);
