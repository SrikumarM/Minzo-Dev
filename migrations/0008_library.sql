-- SPDX-License-Identifier: Apache-2.0
--
-- Milestone M11: the variable groups and secure files of a project's library, and the secret refs
-- of a dispatch. ADR 0019 records the design; docs/variables.md and docs/security.md describe the
-- rules.
-- Forward only: once applied, an older server refuses to start, so servers upgrade before agents.

-- The dispatches statement below waits for a lock on a busy table. Fail the migration (the server
-- exits and is restarted) rather than queue every reader behind that wait.
SET LOCAL lock_timeout = '10s';

-- A variable group of a project. variables is the API shape: each plain variable as
-- {"value": "...", "isSecret": false} and each secret as {"isSecret": true} with no value. secrets
-- is one sealed JSON object {name: value} of the group's secrets (purpose variableGroup.secrets),
-- NULL when it has none. Names are unique per project without regard to case, as connections are.
CREATE TABLE variable_groups (
	id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	project_id bigint      NOT NULL REFERENCES projects,
	name       text        NOT NULL,
	variables  jsonb       NOT NULL CHECK (jsonb_typeof(variables) = 'object'),
	secrets    bytea,
	created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX variable_groups_project_name_key ON variable_groups (project_id, lower(name));

-- A secure file of a project: its content sealed (purpose secureFile.content), at most 1 MiB
-- (TD-65), and its plain size. No route returns content to a user.
CREATE TABLE secure_files (
	id                  bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	project_id          bigint      NOT NULL REFERENCES projects,
	name                text        NOT NULL,
	size                bigint      NOT NULL CHECK (size >= 0),
	content             bytea       NOT NULL,
	uploaded_by_user_id bigint      REFERENCES users ON DELETE SET NULL,
	uploaded_at         timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX secure_files_project_name_key ON secure_files (project_id, lower(name));

-- The secret variables of a dispatch's job, by variable name: {"group": g, "name": v} for a group
-- secret, {"dispatch": id, "step": s, "name": v} for a dependency's secret output. Names only,
-- never a value: the claim opens the named sources and adds them to the answer. NULL: none.
ALTER TABLE dispatches ADD COLUMN secret_refs jsonb;
