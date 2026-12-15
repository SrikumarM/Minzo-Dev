-- SPDX-License-Identifier: Apache-2.0
--
-- An agent's tags are its own, set only by its registration (configure --tags), and a deployment to
-- a pool resource selects agents by them (ADR 0067). Tags set on a pool resource, or on an agent
-- inside one, came from the web UI: they are dropped and not carried over. An agent that is a
-- resource of its own keeps that resource's tags, and starts with them as its own too, so it need
-- not register again.

SET LOCAL lock_timeout = '10s';

ALTER TABLE agents ADD COLUMN tags text[] NOT NULL DEFAULT '{}';
UPDATE agents a SET tags = s.tags
	FROM (SELECT r.agent_id, array_agg(DISTINCT t ORDER BY t) AS tags
		FROM environment_resources r, unnest(r.tags) t WHERE r.agent_id IS NOT NULL GROUP BY r.agent_id) s
	WHERE s.agent_id = a.id;

UPDATE environment_resources SET tags = '{}' WHERE pool_id IS NOT NULL;
DROP TABLE environment_resource_agent_tags;
