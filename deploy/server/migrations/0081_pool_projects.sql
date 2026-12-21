-- SPDX-License-Identifier: Apache-2.0
--
-- A pool serves every project, now and later, or only the projects listed in pool_projects (ADR
-- 0075; none: no project). Every pool that exists keeps serving all of them.

SET LOCAL lock_timeout = '10s';

ALTER TABLE pools ADD COLUMN all_projects boolean NOT NULL DEFAULT true;
CREATE TABLE pool_projects (
	pool_id    bigint NOT NULL REFERENCES pools ON DELETE CASCADE,
	project_id bigint NOT NULL REFERENCES projects ON DELETE CASCADE,
	PRIMARY KEY (pool_id, project_id)
);
CREATE INDEX pool_projects_project_idx ON pool_projects (project_id);
