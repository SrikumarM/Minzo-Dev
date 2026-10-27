-- SPDX-License-Identifier: Apache-2.0
--
-- Milestone M14: the environment of each deployment job instance, and the indexes the web UI's
-- pipeline list and current deployments read. ADR 0021 records the design; docs/api/rest.md
-- describes the endpoints.
-- Forward only: once applied, an older server refuses to start, so servers upgrade before agents.

-- The runs, run_jobs and dispatches statements below wait for a lock on busy tables. Fail the
-- migration (the server exits and is restarted) rather than queue every reader behind that wait.
SET LOCAL lock_timeout = '10s';

-- For the newest run of each pipeline, which the pipeline list reads.
CREATE INDEX runs_pipeline_id_idx ON runs (pipeline_id, id);

-- The environment name a deployment instance deploys to, from its Plan job. NULL: not a
-- deployment. Earlier runs get it from their plan by stage and job name, so every matrix leg and
-- parallel slot of a job gets the same one.
ALTER TABLE run_jobs ADD COLUMN environment text;
UPDATE run_jobs j SET environment = pj->'environment'->>'name'
	FROM run_stages s, runs r, jsonb_array_elements(r.plan->'stages') ps, jsonb_array_elements(ps->'jobs') pj
	WHERE j.kind = 'deployment' AND s.id = j.stage_id AND r.id = j.run_id AND ps->>'name' = s.name
		AND pj->>'name' = j.name;
-- For the deployments to an environment, newest run first.
CREATE INDEX run_jobs_environment_idx ON run_jobs (environment, run_id) WHERE kind = 'deployment';

-- For the newest deployment that succeeded on each environment resource.
CREATE INDEX dispatches_lifecycle_succeeded_idx ON dispatches (environment_resource_id, id)
	WHERE hook = 'lifecycle' AND result IN ('Succeeded', 'SucceededWithIssues');
