-- SPDX-License-Identifier: Apache-2.0
--
-- Template libraries: named sets of template files a project keeps on the server, with a linear
-- version history, tags and an optional git repository to push to and pull from. ADR 0027 records
-- the design; docs/templates.md describes the rules.

-- A library of a project. Names are unique per project without regard to case. The sync_* columns
-- are the git connection, repository, branch and folder the last push or pull used.
CREATE TABLE template_libraries (
	id                 bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	project_id         bigint      NOT NULL REFERENCES projects,
	name               text        NOT NULL,
	description        text        NOT NULL DEFAULT '',
	created_by_user_id bigint      REFERENCES users,
	created_at         timestamptz NOT NULL DEFAULT now(),
	sync_connection_id bigint      REFERENCES connections ON DELETE SET NULL,
	sync_repo          text        NOT NULL DEFAULT '',
	sync_branch        text        NOT NULL DEFAULT '',
	sync_folder        text        NOT NULL DEFAULT '',
	synced_at          timestamptz,
	synced_commit      text        NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX template_libraries_project_name_key ON template_libraries (project_id, lower(name));

-- A version: the full set of files {path: text} after one change. number counts from 1 per library;
-- id is the content id a pipeline pins (40 lowercase hex), and parent the id of the version before.
CREATE TABLE template_versions (
	library_id     bigint      NOT NULL REFERENCES template_libraries ON DELETE CASCADE,
	number         int         NOT NULL CHECK (number > 0),
	id             text        NOT NULL CHECK (id ~ '^[0-9a-f]{40}$'),
	parent         text        NOT NULL DEFAULT '',
	message        text        NOT NULL,
	files          jsonb       NOT NULL CHECK (jsonb_typeof(files) = 'object'),
	author_user_id bigint      REFERENCES users,
	author         text        NOT NULL,
	created_at     timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (library_id, number),
	UNIQUE (library_id, id)
);

-- A tag names one version of its library.
CREATE TABLE template_tags (
	library_id bigint      NOT NULL,
	name       text        NOT NULL,
	number     int         NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (library_id, name),
	FOREIGN KEY (library_id, number) REFERENCES template_versions ON DELETE CASCADE
);

-- Every role may read templates where it may read pipelines, and change them where it may edit
-- pipelines, at the same scope. The role admin has no rows: the checker grants it everything.
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'templates.view', scope FROM role_grants WHERE permission = 'pipelines.view'
ON CONFLICT DO NOTHING;
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, p, scope FROM role_grants, unnest(ARRAY['templates.create', 'templates.edit', 'templates.delete']) p
WHERE permission = 'pipelines.edit'
ON CONFLICT DO NOTHING;

-- A replica that reads the newer version reloads its role matrix.
UPDATE rbac_state SET version = version + 1;
