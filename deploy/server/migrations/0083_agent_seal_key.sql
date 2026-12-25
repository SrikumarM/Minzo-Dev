-- SPDX-License-Identifier: Apache-2.0
--
-- An agent's seal key: the X25519 public key the server seals a claim's secrets and connection
-- auth to, so only that agent opens them (docs/security.md). NULL for every agent that exists:
-- it gets plain secrets, as before, until it sends a key.

-- agents is read by every agent call. Fail the migration (the server exits and is restarted)
-- rather than queue every reader behind the lock's wait.
SET LOCAL lock_timeout = '10s';

ALTER TABLE agents ADD COLUMN seal_key bytea CHECK (seal_key IS NULL OR octet_length(seal_key) = 32);
