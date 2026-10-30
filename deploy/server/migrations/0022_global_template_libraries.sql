-- SPDX-License-Identifier: Apache-2.0
--
-- Global template libraries (ADR 0031): a library belongs to no project, like a pool, and applies
-- to every project or to a list of projects. docs/templates.md describes the rules and the upgrade.

-- all_projects: the library applies to every project, now and later; otherwise it applies to the
-- projects listed in template_library_projects (none: to no project).
ALTER TABLE template_libraries ADD COLUMN all_projects boolean NOT NULL DEFAULT false;
CREATE TABLE template_library_projects (
	library_id bigint NOT NULL REFERENCES template_libraries ON DELETE CASCADE,
	project_id bigint NOT NULL REFERENCES projects ON DELETE CASCADE,
	PRIMARY KEY (library_id, project_id)
);
-- Every library keeps applying to the project it belonged to.
INSERT INTO template_library_projects (library_id, project_id) SELECT id, project_id FROM template_libraries;

-- Names become unique across projects. On a clash the oldest library keeps its name and each later
-- one becomes <name>-<project>, cut to 100 characters; when that is taken, <name>-<id>, then
-- <name>-<id>-1, -2 ... until no other library has it. A migration cannot rewrite pipeline YAML,
-- so the table keeps each rename: the server logs one warning per row at the start that applies
-- this file, and a pipeline of the project that still names the old name is refused rather than
-- reading another library of that name. A row outlives its library, so it has no foreign key.
CREATE TABLE template_library_renames (
	library_id bigint      PRIMARY KEY,
	project    text        NOT NULL,
	old_name   text        NOT NULL,
	new_name   text        NOT NULL,
	renamed_at timestamptz NOT NULL DEFAULT now()
);
DO $$
DECLARE
	r         record;
	n         int;
	suffix    text;
	candidate text;
BEGIN
	FOR r IN SELECT x.id, x.name, x.project FROM (
		SELECT l.id, l.name, p.name AS project, row_number() OVER (PARTITION BY lower(l.name) ORDER BY l.created_at, l.id) AS n
		FROM template_libraries l JOIN projects p ON p.id = l.project_id) x
		WHERE x.n > 1 ORDER BY x.id
	LOOP
		candidate := left(r.name || '-' || r.project, 100);
		n := 0;
		WHILE EXISTS (SELECT FROM template_libraries l WHERE lower(l.name) = lower(candidate) AND l.id <> r.id) LOOP
			suffix := '-' || r.id || CASE WHEN n > 0 THEN '-' || n ELSE '' END;
			candidate := left(r.name, 100 - length(suffix)) || suffix;
			n := n + 1;
		END LOOP;
		UPDATE template_libraries SET name = candidate WHERE id = r.id;
		INSERT INTO template_library_renames (library_id, project, old_name, new_name) VALUES (r.id, r.project, r.name, candidate);
	END LOOP;
END $$;

DROP INDEX template_libraries_project_name_key;
ALTER TABLE template_libraries DROP COLUMN project_id;
CREATE UNIQUE INDEX template_libraries_name_key ON template_libraries (lower(name));

-- Role grants stay as they are: a role's templates.* grants now apply through a user's global
-- role assignment, as pools.* do, and no longer through a project assignment (docs/rbac.md).
