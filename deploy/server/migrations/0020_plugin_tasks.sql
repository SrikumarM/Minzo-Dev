-- SPDX-License-Identifier: Apache-2.0
--
-- Plugin tasks (ADR 0029, docs/plugin-sdk.md): bundles imported with ci-server task import or
-- POST /api/tasks/import. A bundle is immutable: one row per task id and version, never updated.

-- The name of each plugin task id. One id per name in any case, and one name per id, so a step's
-- Name@Major always means one task and a later version cannot rename it.
CREATE TABLE plugin_task_names (
	task_id uuid PRIMARY KEY,
	name    text NOT NULL CHECK (name <> '')
);
CREATE UNIQUE INDEX plugin_task_names_name ON plugin_task_names (lower(name));

-- One imported version. version is major.minor.patch, also kept as numbers for the highest-version
-- pick of the compile; manifest is task.yaml as JSON (tasks.Plugin). The zip lives in the object
-- store under object_key (tasks/<id>/<version>-<random>.zip); sha256 and size are its own, which the
-- job message carries for the agent to check. imported_by_user_id is NULL for a CLI import.
CREATE TABLE plugin_tasks (
	task_id             uuid        NOT NULL REFERENCES plugin_task_names,
	version             text        NOT NULL,
	major               integer     NOT NULL CHECK (major >= 1),
	minor               integer     NOT NULL CHECK (minor >= 0),
	patch               integer     NOT NULL CHECK (patch >= 0),
	manifest            jsonb       NOT NULL,
	object_key          text        NOT NULL UNIQUE,
	sha256              text        NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
	size                bigint      NOT NULL CHECK (size > 0),
	imported_by_user_id bigint      REFERENCES users ON DELETE SET NULL,
	imported_at         timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (task_id, version),
	UNIQUE (task_id, major, minor, patch),
	-- The text and the numbers are one version, so the two unique keys agree.
	CHECK (version = major::text || '.' || minor::text || '.' || patch::text)
);
