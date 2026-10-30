-- SPDX-License-Identifier: Apache-2.0
-- Agent key authentication and centrally requested self-updates (ADRs 0033 and 0034).

ALTER TABLE agents ALTER COLUMN secret_hash DROP NOT NULL;
ALTER TABLE agents ADD COLUMN public_key bytea;
ALTER TABLE agents ADD COLUMN access_hash bytea UNIQUE;
ALTER TABLE agents ADD COLUMN access_expires_at timestamptz;
ALTER TABLE agents ADD COLUMN last_assertion_at timestamptz;
ALTER TABLE agents ADD COLUMN update_requested_version text;
ALTER TABLE agents ADD COLUMN update_status text NOT NULL DEFAULT ''
  CHECK (update_status IN ('', 'pending', 'updating', 'done', 'failed'));
ALTER TABLE agents ADD COLUMN update_error text NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN update_requested_at timestamptz;
ALTER TABLE agents ADD COLUMN update_finished_at timestamptz;
ALTER TABLE agents ADD CONSTRAINT agents_credential_check CHECK (public_key IS NOT NULL OR secret_hash IS NOT NULL);
ALTER TABLE agents ADD CONSTRAINT agents_public_key_length CHECK (public_key IS NULL OR octet_length(public_key) = 32);
ALTER TABLE agents ADD CONSTRAINT agents_access_hash_length CHECK (access_hash IS NULL OR octet_length(access_hash) = 32);

INSERT INTO role_grants (role_id, permission, scope)
SELECT role_id, 'agents.update', scope FROM role_grants WHERE permission = 'agents.edit'
ON CONFLICT DO NOTHING;
UPDATE rbac_state SET version = version + 1;
