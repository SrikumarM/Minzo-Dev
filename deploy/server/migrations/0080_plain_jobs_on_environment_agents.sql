-- SPDX-License-Identifier: Apache-2.0
--
-- An agent of an environment takes only the jobs of stages that deploy to it, so a job cannot reach
-- its machine without the environment's checks (ADR 0074). allow_plain_jobs lifts that for a pool.
-- stage_environments holds the environments the dispatch's stage deploys to, empty for none; NULL is
-- a dispatch queued before this migration, which any agent of its pool still takes.

SET LOCAL lock_timeout = '10s';

ALTER TABLE pools ADD COLUMN allow_plain_jobs boolean NOT NULL DEFAULT false;
ALTER TABLE dispatches ADD COLUMN stage_environments bigint[];
