-- SPDX-License-Identifier: Apache-2.0
--
-- Retention policies (ADR 0037): a global default, a project override and a pipeline override of
-- how many finished runs, and for how long, the pruner keeps, and how long and how large a
-- pipeline's cache may grow. NULL inherits from the next wider level; 0 is "no limit".
-- Forward only: once applied, an older server refuses to start, so servers upgrade before agents.

CREATE TABLE retention_policies (
	id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	project_id    bigint REFERENCES projects ON DELETE CASCADE,
	pipeline_id   bigint REFERENCES pipelines ON DELETE CASCADE,
	keep_runs     integer CHECK (keep_runs BETWEEN 0 AND 100000),
	keep_days     integer CHECK (keep_days BETWEEN 0 AND 3650),
	cache_days    integer CHECK (cache_days BETWEEN 0 AND 3650),
	cache_max_mb  integer CHECK (cache_max_mb BETWEEN 0 AND 10000000),
	updated_at    timestamptz NOT NULL DEFAULT now(),
	updated_by_user_id bigint REFERENCES users,
	-- global: neither; project: project_id; pipeline: pipeline_id
	CHECK (project_id IS NULL OR pipeline_id IS NULL)
);
CREATE UNIQUE INDEX retention_policies_global_idx ON retention_policies ((true)) WHERE project_id IS NULL AND pipeline_id IS NULL;
CREATE UNIQUE INDEX retention_policies_project_idx ON retention_policies (project_id) WHERE project_id IS NOT NULL;
CREATE UNIQUE INDEX retention_policies_pipeline_idx ON retention_policies (pipeline_id) WHERE pipeline_id IS NOT NULL;


-- A restore sets it, so the cache size cap evicts the least recently used entry first.
ALTER TABLE cache_entries ADD COLUMN last_used_at timestamptz;

-- retention.view goes to every role that holds runs.view at All; retention.edit and
-- retention.defaults.edit are held by the role admin only (it holds every catalogue permission).
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'retention.view', 'all' FROM role_grants WHERE permission = 'runs.view' AND scope = 'all'
ON CONFLICT DO NOTHING;
UPDATE rbac_state SET version = version + 1;
