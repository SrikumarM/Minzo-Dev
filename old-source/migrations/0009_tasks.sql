-- SPDX-License-Identifier: Apache-2.0
--
-- Milestone M12: the connection refs of a dispatch, the entries of the pipeline cache, and the
-- results of pool: server HttpRequest steps. ADR 0020 records the design; docs/api/agent-protocol.md
-- describes the routes and the connections of a job message.
-- Forward only: once applied, an older server refuses to start, so servers upgrade before agents.

-- The dispatches statement below waits for a lock on a busy table. Fail the migration (the server
-- exits and is restarted) rather than queue every reader behind that wait.
SET LOCAL lock_timeout = '10s';

-- The registry and generic connections the steps of a dispatch's job name, as {name: kind}, with
-- each name expanded by the job's dispatch-time variables. Names only, never auth: the claim
-- opens the connection of that name and kind and adds it to the answer. NULL: none.
ALTER TABLE dispatches ADD COLUMN connection_refs jsonb;

-- One entry of a pipeline's cache: the archive a PipelineCache step saved under key in scope, the
-- full branch ref of the saving run (refs/pull/<n>/head for a pull request run). object_key names
-- the archive in the bucket and size its committed bytes. created_at is when the save committed;
-- retention deletes an entry 7 days after it and queues its object in object_deletions. The first
-- save of a key in a scope wins: a later commit conflicts and does nothing.
CREATE TABLE cache_entries (
	id          bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	pipeline_id bigint      NOT NULL REFERENCES pipelines,
	scope       text        NOT NULL CHECK (scope <> ''),
	key         text        NOT NULL CHECK (key <> ''),
	object_key  text        NOT NULL UNIQUE,
	size        bigint      NOT NULL CHECK (size >= 0),
	created_at  timestamptz NOT NULL DEFAULT now()
);
-- Serves the exact lookup, the restore-key prefix search (key LIKE 'prefix%', which needs
-- text_pattern_ops under any collation) and the first-save-wins conflict.
CREATE UNIQUE INDEX cache_entries_pipeline_scope_key ON cache_entries (pipeline_id, scope, key text_pattern_ops);
-- For the retention pass, which deletes entries by the age of their save.
CREATE INDEX cache_entries_created_idx ON cache_entries (created_at);

-- The result of one attempt of a pool: server HttpRequest step: step is the step's index in its
-- Plan job, attempt the attempt the scheduler sent. The leader's worker writes it once the request
-- ends and never touches job state; the next reconcile folds it into the step. status is the HTTP
-- status, 0 when no response came; passed is the verdict on status and successCriteria; message
-- is the masked status line, body excerpt or error for the step's record.
CREATE TABLE run_server_results (
	run_job_id bigint      NOT NULL REFERENCES run_jobs,
	step       integer     NOT NULL CHECK (step >= 0),
	attempt    integer     NOT NULL CHECK (attempt >= 0),
	status     integer     NOT NULL CHECK (status >= 0),
	passed     boolean     NOT NULL,
	message    text        NOT NULL DEFAULT '',
	created_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (run_job_id, step, attempt)
);
