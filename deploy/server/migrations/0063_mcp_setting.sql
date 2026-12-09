-- SPDX-License-Identifier: Apache-2.0
--
-- The MCP endpoint switch moves from the MZ_MCP_ENABLED environment variable into the database, so
-- an admin turns POST /api/mcp on or off in Organization preferences, with no restart, and every
-- replica reads the same value. On by default, as the variable was.

SET LOCAL lock_timeout = '10s';

ALTER TABLE org_settings ADD COLUMN mcp_enabled boolean NOT NULL DEFAULT true;
