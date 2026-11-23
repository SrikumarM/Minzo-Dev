-- SPDX-License-Identifier: Apache-2.0
--
-- The delivery path: where an environment sits in its project's deployment order, and whether a
-- deploy to it is a production deploy. Until now an environment carried neither, so a client
-- drawing the path left to right could only sort by id, which is creation order and not the
-- pipeline order, and could only recognise production by matching the literal name 'Production',
-- which is wrong for every project that calls it prod, live, or anything in another language.
--
-- environments is a small table, but the dispatch and deployment queries join it, so fail rather
-- than queue those readers behind the ACCESS EXCLUSIVE lock the ALTERs below take.
SET LOCAL lock_timeout = '10s';

-- production is a boolean and not a kind enum. The only question asked of it is whether a deploy
-- here counts as a production deploy, and a project with regional production environments must be
-- able to answer yes for several rows at once. A kind would additionally have to decide what every
-- other environment is (test? qa? sandbox?), which nothing reads.
--
-- NOT NULL with a constant DEFAULT is metadata only since PostgreSQL 11: no rewrite of the table.
ALTER TABLE environments ADD COLUMN production boolean NOT NULL DEFAULT false;

-- Backfill: only an exact name, ignoring case, is marked. Substring matching would flag preprod,
-- pre-production and non-prod, and a wrong flag here makes the production deploys figure wrong and
-- misleads a reader about what is live. A project whose production environment answers to none of
-- these names keeps every row false; nothing is inferred from created_at or from being last.
-- Several matches in one project are all marked, on purpose.
--
-- Such a project then reads as having no production environment, and until there is a route that
-- updates an environment (POST only sets these fields at creation) nothing but SQL can correct it.
UPDATE environments SET production = true WHERE lower(name) IN ('production', 'prod', 'prd', 'live');

-- position orders the environments of one project, from 1. It is added nullable, backfilled and
-- then constrained, because ADD COLUMN ... NOT NULL with no default fails outright on a table that
-- already has rows.
--
-- There is deliberately no UNIQUE (project_id, position): two environments of a project may share
-- one. That makes a reorder a plain UPDATE per row, in any order, with nothing to collide with
-- halfway through, and it keeps two concurrent creates that both compute max + 1 from turning into
-- the 409 that store.conflict makes of every unique violation. A reader breaks the tie on id.
ALTER TABLE environments ADD COLUMN position integer;

-- created_at is the only signal there is, and it is often not the pipeline order: a project
-- frequently gets its production environment first and a staging one later, which would draw the
-- path backwards. Ordering the production rows last fixes that case (false sorts before true);
-- everything else keeps creation order. A wrong position only draws the path in the wrong order,
-- where a wrong production flag would make the production deploys figure wrong, so the position
-- rule may guess and the flag rule may not.
--
-- The backfill puts production last, but a create appends, so an environment added after the
-- upgrade lands after it. Nothing can move it until there is a route that updates an environment.
UPDATE environments e SET position = n.position
	FROM (SELECT id, row_number() OVER (PARTITION BY project_id ORDER BY production, created_at, id) AS position
		FROM environments) n
	WHERE n.id = e.id;

-- The DEFAULT is for a row inserted without a position (a hand-written INSERT or a fixture);
-- store.CreateEnvironmentBy appends with max + 1. Such a row sorts first, which is visible on the
-- page, rather than failing the insert.
ALTER TABLE environments
	ALTER COLUMN position SET NOT NULL,
	ALTER COLUMN position SET DEFAULT 1,
	ADD CONSTRAINT environments_position_check CHECK (position >= 1);
