-- SPDX-License-Identifier: Apache-2.0
--
-- An admin can mark one uploaded agent version as the default. The plain download names
-- (/download/minzo-client-linux-amd64 and the rest), which install-agent.sh and install-agent.ps1
-- fetch, then serve that version instead of the newest upload, and the fleet update offer targets it.
-- At most one row is the default; none means the newest upload, as before.

SET LOCAL lock_timeout = '10s';

ALTER TABLE agent_versions ADD COLUMN is_default boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX agent_versions_one_default ON agent_versions (is_default) WHERE is_default;
