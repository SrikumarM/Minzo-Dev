-- SPDX-License-Identifier: Apache-2.0
--
-- Database backups (ADR 0047): S3 destinations, scheduled jobs that bind to one, and the history
-- of their runs. A destination holds no credential: the server reaches it with the artifact
-- store's. backups.view, backups.manage and backups.restore are held by the role admin only (it
-- holds every catalogue permission), so no grant is added here.
-- Forward only: once applied, an older server refuses to start, so servers upgrade before agents.

CREATE TABLE backup_destinations (
	id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	name       text NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 100),
	bucket     text NOT NULL CHECK (length(bucket) BETWEEN 3 AND 63),
	prefix     text NOT NULL DEFAULT '' CHECK (length(prefix) <= 200),
	region     text NOT NULL DEFAULT '' CHECK (length(region) <= 50),
	endpoint   text NOT NULL DEFAULT '' CHECK (length(endpoint) <= 300),
	created_at timestamptz NOT NULL DEFAULT now(),
	updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE backup_jobs (
	id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	name           text NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 100),
	-- a destination with jobs cannot be deleted
	destination_id bigint NOT NULL REFERENCES backup_destinations,
	cron           text NOT NULL,
	keep_last      integer NOT NULL CHECK (keep_last BETWEEN 1 AND 1000),
	enabled        boolean NOT NULL DEFAULT true,
	public_key     text NOT NULL,
	created_at     timestamptz NOT NULL DEFAULT now(),
	updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX backup_jobs_destination_idx ON backup_jobs (destination_id);

CREATE TABLE backup_runs (
	id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	job_id        bigint NOT NULL REFERENCES backup_jobs ON DELETE CASCADE,
	trigger       text NOT NULL CHECK (trigger IN ('schedule', 'manual', 'safety')),
	status        text NOT NULL CHECK (status IN ('queued', 'running', 'succeeded', 'failed')),
	-- the cron minute a scheduled run is for, so two passes queue it once
	scheduled_for timestamptz,
	requested_by_user_id bigint REFERENCES users ON DELETE SET NULL,
	queued_at     timestamptz NOT NULL DEFAULT now(),
	started_at    timestamptz,
	finished_at   timestamptz,
	size_bytes    bigint,
	object_key    text,
	error         text,
	UNIQUE (job_id, scheduled_for)
);
CREATE INDEX backup_runs_job_idx ON backup_runs (job_id, id DESC);
CREATE INDEX backup_runs_queued_idx ON backup_runs (id) WHERE status = 'queued';
