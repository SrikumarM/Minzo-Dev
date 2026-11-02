-- SPDX-License-Identifier: Apache-2.0
--
-- The Jobs tab of a pool lists its dispatches newest first. The agent's tab uses
-- dispatches_agent_idx (0021).
CREATE INDEX dispatches_pool_idx ON dispatches (pool_id, id DESC);
