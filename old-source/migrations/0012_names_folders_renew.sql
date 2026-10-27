-- SPDX-License-Identifier: Apache-2.0
--
-- Milestone M14d: project, pool and environment names keep the case typed and are unique without
-- it, pipeline folders become records, and the permissions that renew a registration token and
-- create or delete a folder join the catalogue. ADR 0025 records the design. Every M14d schema
-- change is in this one file (plan KTD2).
-- Forward only: once applied, an older server refuses to start, so servers upgrade before agents.

-- The three tables are small and the statements below take brief locks; fail the migration (the
-- server exits and is restarted) rather than queue every reader behind a wait.
SET LOCAL lock_timeout = '10s';

-- Names are normally lowercase today, so no two differ only by case. If a database holds such a pair
-- (a row inserted by hand), the indexes below would fail with a bare duplicate-key error; say which
-- rows collide instead, so the operator can rename one of each pair and restart.
DO $$
DECLARE clash text;
BEGIN
	SELECT string_agg(what || ' ' || names, '; ' ORDER BY what, names) INTO clash FROM (
		SELECT 'project' AS what, string_agg(name, ' / ' ORDER BY id) AS names FROM projects
			GROUP BY lower(name) HAVING count(*) > 1
		UNION ALL
		SELECT 'pool', string_agg(name, ' / ' ORDER BY id) FROM pools GROUP BY lower(name) HAVING count(*) > 1
		UNION ALL
		SELECT 'environment of project ' || p.name, string_agg(e.name, ' / ' ORDER BY e.id)
			FROM environments e JOIN projects p ON p.id = e.project_id GROUP BY p.id, p.name, lower(e.name) HAVING count(*) > 1
	) x;
	IF clash IS NOT NULL THEN
		RAISE EXCEPTION 'migration 0012 makes names unique without case, but these names collide: %. Rename or delete one of each, then start the server again', clash;
	END IF;
END $$;

-- The indexes come first, so uniqueness is never missing between the two steps.
CREATE UNIQUE INDEX projects_name_lower_key ON projects (lower(name));
CREATE UNIQUE INDEX pools_name_lower_key ON pools (lower(name));
CREATE UNIQUE INDEX environments_project_name_lower_key ON environments (project_id, lower(name));
ALTER TABLE projects DROP CONSTRAINT projects_name_key;
ALTER TABLE pools DROP CONSTRAINT pools_name_key;
ALTER TABLE environments DROP CONSTRAINT environments_project_id_name_key;

-- A folder is a /-separated path that exists while a record or a pipeline (pipelines.folder) uses
-- it. A record lets an empty folder exist; the path is unique inside the project without case.
CREATE TABLE pipeline_folders (
	id                 bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	project_id         bigint      NOT NULL REFERENCES projects,
	path               text        NOT NULL,
	created_by_user_id bigint      REFERENCES users,
	created_at         timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX pipeline_folders_path_key ON pipeline_folders (project_id, lower(path));

-- The new permissions go to every role that holds the nearest existing one, at the same scope.
-- The role admin has no rows: the checker grants it every catalogue permission.
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'regtokens.renew', scope FROM role_grants WHERE permission = 'regtokens.revoke';
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'pipelines.folders.create', scope FROM role_grants WHERE permission = 'pipelines.create';
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'pipelines.folders.delete', scope FROM role_grants WHERE permission = 'pipelines.move';

-- A replica that reads the newer version reloads its role matrix.
UPDATE rbac_state SET version = version + 1;
