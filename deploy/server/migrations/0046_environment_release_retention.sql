-- SPDX-License-Identifier: Apache-2.0
--
-- Keep the newest N releases of each environment (ADR 0061). A release is a run whose started
-- deployment jobs to an environment all passed; today the environment lease keeps exactly one per
-- (pipeline, environment), the current deployment. These two columns make that N configurable:
--
--   - environments.keep_releases: N for one environment. NULL inherits; 0 keeps nothing beyond the
--     other leases (an operator switches a noisy non-prod environment off); a positive number keeps
--     that many. Applies to any environment, production or not.
--   - retention_policies.keep_prod_releases: the project- and global-level default for production
--     environments, so "all prod environments keep 2" is one setting. NULL inherits; 0 is off.
--
-- Resolution (store.derivedLeases, mirroring store.EffectivePolicy): environments.keep_releases,
-- else keep_prod_releases at the project then the global level when the environment is production,
-- else the built-in floor 1. The floor at 1 means an upgraded server behaves exactly as before
-- (N = 1, the current deployment) until someone raises it: no release is suddenly dropped or kept.
--
-- Forward only: once applied, an older server refuses to start, so servers upgrade before agents.
--
-- environments is small, but the dispatch and deployment queries join it, so fail rather than queue
-- those readers behind the ACCESS EXCLUSIVE lock the ALTER takes.
SET LOCAL lock_timeout = '10s';

-- NULL inherits; a constant-less ADD COLUMN is metadata only, no table rewrite.
ALTER TABLE environments ADD COLUMN keep_releases integer
	CHECK (keep_releases IS NULL OR keep_releases BETWEEN 0 AND 1000);

ALTER TABLE retention_policies ADD COLUMN keep_prod_releases integer
	CHECK (keep_prod_releases IS NULL OR keep_prod_releases BETWEEN 0 AND 1000);

-- The derived-lease query ranks the passing deployments per (pipeline, environment) by run_id, so it
-- reads run_jobs by environment and run (TD-88 already flags this query as recomputed per call).
-- Partial on kind = 'deployment' so the index holds only deployment jobs. CREATE INDEX takes SHARE
-- on run_jobs; CONCURRENTLY cannot be used because the migration runner wraps each file in one
-- transaction (store/migrate.go), and an operator whose table is too large to block builds it
-- CONCURRENTLY by hand before upgrading, when IF NOT EXISTS makes this a no-op (as 0044 documents).
CREATE INDEX IF NOT EXISTS run_jobs_deployment_env_idx ON run_jobs (environment, run_id) WHERE kind = 'deployment';
