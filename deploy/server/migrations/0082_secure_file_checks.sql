-- SPDX-License-Identifier: Apache-2.0
--
-- A secure file gets properties, pipeline permissions and checks (approval, branch control), as an
-- environment has checks (ADR 0076). Every file that exists stays open to all pipelines of its
-- project and has no check, so no run changes.

-- The approvals and run_stages statements below wait for a lock on busy tables. Fail the migration
-- (the server exits and is restarted) rather than queue every reader behind that wait.
SET LOCAL lock_timeout = '10s';

-- properties: name/value notes, shown only. all_pipelines: every pipeline of the project may use
-- the file; false: only those in secure_file_pipelines (none: no pipeline).
ALTER TABLE secure_files ADD COLUMN properties jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(properties) = 'object'),
	ADD COLUMN all_pipelines boolean NOT NULL DEFAULT true;
CREATE TABLE secure_file_pipelines (
	secure_file_id bigint NOT NULL REFERENCES secure_files ON DELETE CASCADE,
	pipeline_id    bigint NOT NULL REFERENCES pipelines ON DELETE CASCADE,
	PRIMARY KEY (secure_file_id, pipeline_id)
);
CREATE INDEX secure_file_pipelines_pipeline_idx ON secure_file_pipelines (pipeline_id);

-- The checks of a secure file, evaluated in ordinal order, shaped as environment_checks.
CREATE TABLE secure_file_checks (
	id             bigint  GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	secure_file_id bigint  NOT NULL REFERENCES secure_files ON DELETE CASCADE,
	ordinal        integer NOT NULL CHECK (ordinal >= 1),
	kind           text    NOT NULL CHECK (kind IN ('branch_control', 'approval')),
	config         jsonb   NOT NULL CHECK (jsonb_typeof(config) = 'object'),
	UNIQUE (secure_file_id, ordinal),
	UNIQUE (secure_file_id, kind)
);

-- An approval of kind secureFile holds one stage at a secure file's approval check. resource_name
-- keeps the file's name for the history once the file is deleted.
ALTER TABLE approvals ADD COLUMN secure_file_id bigint REFERENCES secure_files ON DELETE SET NULL,
	ADD COLUMN resource_name text,
	DROP CONSTRAINT approvals_kind_check,
	ADD CONSTRAINT approvals_kind_check CHECK (kind IN ('environment', 'manual', 'secureFile')),
	ADD CONSTRAINT approvals_secure_file_check CHECK ((kind = 'secureFile') = (resource_name IS NOT NULL));
CREATE UNIQUE INDEX approvals_stage_secure_file_key ON approvals (stage_id, secure_file_id)
	WHERE kind = 'secureFile' AND status <> 'canceled';
CREATE INDEX approvals_secure_file_idx ON approvals (secure_file_id) WHERE secure_file_id IS NOT NULL;

-- A stage that waits for an approval names the environment or the secure file it waits on; a lock
-- is always an environment's.
ALTER TABLE run_stages ADD COLUMN waiting_secure_file_id bigint REFERENCES secure_files,
	DROP CONSTRAINT run_stages_check1,
	ADD CONSTRAINT run_stages_waiting_on_check CHECK (CASE
		WHEN waiting_reason = 'approval' THEN (waiting_environment_id IS NULL) <> (waiting_secure_file_id IS NULL)
		WHEN waiting_reason = 'lock' THEN waiting_environment_id IS NOT NULL AND waiting_secure_file_id IS NULL
		ELSE waiting_environment_id IS NULL AND waiting_secure_file_id IS NULL END);
CREATE INDEX run_stages_secure_file_wait_idx ON run_stages (waiting_secure_file_id) WHERE waiting_secure_file_id IS NOT NULL;

-- No one loses or gains a power: editing a file goes to who may upload one, its checks to who may
-- edit an environment's.
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'securefiles.edit', scope FROM role_grants WHERE permission = 'securefiles.upload'
ON CONFLICT (role_id, permission) DO NOTHING;
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'securefiles.checks.edit', scope FROM role_grants WHERE permission = 'environments.checks.edit'
ON CONFLICT (role_id, permission) DO NOTHING;

-- Every replica reloads its role matrix on the next request (plan R25).
UPDATE rbac_state SET version = version + 1;
