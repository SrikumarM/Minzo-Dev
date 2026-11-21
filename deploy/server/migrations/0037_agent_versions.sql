-- SPDX-License-Identifier: Apache-2.0
--
-- Uploaded agent versions (ADR 0058). Until now an operator copied the built agent binaries into
-- deploy/server/agents/ before building the server image, so publishing a new agent build meant
-- building and rolling a server image, and only ever one version existed (TD-270). These two
-- tables hold several uploaded versions in the artifact bucket, so an agent can be updated to a
-- chosen one and rolled back to the one before.
--
-- There is no state column on purpose. Which version is current, which agents run it and which
-- are updating to it change on every heartbeat, so a stored state would be stale almost always;
-- all of that is derived from the agents table when a version is read.

CREATE TABLE agent_versions (
	version    text PRIMARY KEY,
	created_by bigint REFERENCES users ON DELETE SET NULL,
	created_at timestamptz NOT NULL DEFAULT now()
);

-- A file is immutable once uploaded: the primary key refuses a second upload of the same name in
-- the same version, and that refusal is answered 409 rather than overwriting, because replacing
-- an object while an agent is halfway through downloading it breaks that agent's checksum.
--
-- object_key is UNIQUE so no two rows can ever name one object, which would make a delete of
-- either one remove the other's bytes. The key carries a random part, so a refused or racing
-- upload cannot overwrite the stored object of the row that won.
CREATE TABLE agent_version_files (
	version     text NOT NULL REFERENCES agent_versions ON DELETE CASCADE,
	name        text NOT NULL,
	os          text NOT NULL,
	arch        text NOT NULL DEFAULT '',
	kind        text NOT NULL CHECK (kind IN ('binary', 'package', 'script')),
	object_key  text NOT NULL UNIQUE,
	size        bigint NOT NULL CHECK (size > 0),
	sha256      text NOT NULL,
	uploaded_by bigint REFERENCES users ON DELETE SET NULL,
	uploaded_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (version, name)
);

-- One self-update binary per version and platform: an agent asking for a version must get one
-- answer, not a choice.
CREATE UNIQUE INDEX agent_version_files_binary_idx ON agent_version_files (version, os, arch)
	WHERE kind = 'binary';

-- Which version an agent's update last failed on. The heartbeat clears update_requested_version
-- when an agent reports a failure, so without this column nothing records what failed, and a
-- version whose binary does not start would look unused on its row.
ALTER TABLE agents ADD COLUMN update_failed_version text;

-- agents.versions is new. It is granted to every role that holds tasks.import, because both ship
-- code that agents execute as their service account: a task bundle, and now the agent binary
-- itself. The conflict clause keeps a scope that is already there rather than widening it, though
-- agents.versions is not ownable so only 'all' can be written.
INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'agents.versions', scope FROM role_grants WHERE permission = 'tasks.import'
ON CONFLICT (role_id, permission) DO NOTHING;

UPDATE rbac_state SET version = version + 1;
