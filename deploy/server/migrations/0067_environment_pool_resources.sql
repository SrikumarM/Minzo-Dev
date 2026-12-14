-- SPDX-License-Identifier: Apache-2.0
--
-- A pool can be an environment resource (ADR 0067): a deployment with resourceType pool targets
-- its agents. A resource row now names an agent or a pool, exactly one of them, and a pool resource
-- carries tags per agent, in that environment only. The pool resource takes the pool's name, so the
-- name index keeps one namespace per environment for both kinds. A pool cannot be deleted while it
-- is a resource; existing rows keep their agent and nothing is backfilled.

SET LOCAL lock_timeout = '10s';

ALTER TABLE environment_resources
	ALTER COLUMN agent_id DROP NOT NULL,
	ADD COLUMN pool_id bigint REFERENCES pools ON DELETE RESTRICT,
	ADD CONSTRAINT environment_resources_agent_or_pool CHECK ((agent_id IS NULL) <> (pool_id IS NULL));
CREATE UNIQUE INDEX environment_resources_pool_key ON environment_resources (environment_id, pool_id)
	WHERE pool_id IS NOT NULL;
CREATE INDEX environment_resources_pool_idx ON environment_resources (pool_id) WHERE pool_id IS NOT NULL;

CREATE TABLE environment_resource_agent_tags (
	resource_id bigint NOT NULL REFERENCES environment_resources ON DELETE CASCADE,
	agent_id    bigint NOT NULL REFERENCES agents ON DELETE CASCADE,
	tags        text[] NOT NULL DEFAULT '{}',
	PRIMARY KEY (resource_id, agent_id)
);
CREATE INDEX environment_resource_agent_tags_agent_idx ON environment_resource_agent_tags (agent_id);
