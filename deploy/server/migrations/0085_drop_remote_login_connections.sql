-- SPDX-License-Identifier: Apache-2.0
--
-- The remote-login tasks are removed (2026-12-25): work on a machine runs on an agent installed on
-- that machine. Their ssh and winrm connection kinds go with them, and so does every connection of
-- those kinds. Each table that references a connection deletes its rows with it (ON DELETE CASCADE)
-- or clears the reference (ON DELETE SET NULL); an ssh or winrm connection has no repository.

-- Replacing the check scans connections under a brief lock; fail the migration (the server exits
-- and is restarted) rather than queue every reader behind a wait.
SET LOCAL lock_timeout = '10s';

DELETE FROM connections WHERE kind IN ('ssh', 'winrm');

ALTER TABLE connections DROP CONSTRAINT connections_kind_check,
	ADD CONSTRAINT connections_kind_check
		CHECK (kind IN ('github', 'gitlab', 'ms-git-repos', 'generic-git', 'registry', 'package-feed', 'kubernetes', 'generic', 'cloud'));
