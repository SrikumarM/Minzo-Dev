-- SPDX-License-Identifier: Apache-2.0
--
-- A role says where it can be given: globally, in a project, or both (ADR 0073). Every role that exists
-- keeps both, so nobody loses access.

SET LOCAL lock_timeout = '10s';

ALTER TABLE roles ADD COLUMN assignable text NOT NULL DEFAULT 'both' CHECK (assignable IN ('global', 'project', 'both'));
