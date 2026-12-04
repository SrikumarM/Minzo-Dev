-- SPDX-License-Identifier: Apache-2.0
--
-- Contains-search for the audit filter (rebrand). The Audit log filter matched actor, action,
-- target type and target id exactly; it now matches a substring (ILIKE '%value%'), so an admin can
-- find rows without knowing the whole value.
--
-- A substring ILIKE cannot use the plain btree indexes from 0001, so without help it would scan the
-- whole audit_log, which is append-only and never pruned. These trigram GIN indexes let the planner
-- serve the ILIKE from an index instead. pg_trgm is a trusted extension on PostgreSQL 13+, so the
-- database owner may create it without superuser.
--
-- NOTE for a large production audit_log: a plain CREATE INDEX locks the table against writes while it
-- builds. On such an install, build these out of a transaction with CREATE INDEX CONCURRENTLY instead
-- and skip this file, or expect a brief write pause during the upgrade.

SET LOCAL lock_timeout = '10s';

CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE INDEX IF NOT EXISTS audit_log_action_trgm ON audit_log USING gin (action gin_trgm_ops);
CREATE INDEX IF NOT EXISTS audit_log_target_type_trgm ON audit_log USING gin (target_type gin_trgm_ops);
CREATE INDEX IF NOT EXISTS audit_log_target_id_trgm ON audit_log USING gin (target_id gin_trgm_ops);
CREATE INDEX IF NOT EXISTS users_username_trgm ON users USING gin (username gin_trgm_ops);
