-- SPDX-License-Identifier: Apache-2.0
--
-- Batch Gated (ADR 0028): the ssh connection kind, a machine's ssh://host[:port] with a username
-- and a private key or password, which the remote-login tasks SshCommand and SshFileCopy read
-- like a registry connection.

-- Replacing the check scans connections under a brief lock; fail the migration (the server exits
-- and is restarted) rather than queue every reader behind a wait.
SET LOCAL lock_timeout = '10s';

ALTER TABLE connections DROP CONSTRAINT connections_kind_check,
	ADD CONSTRAINT connections_kind_check
		CHECK (kind IN ('github', 'gitlab', 'ms-git-repos', 'generic-git', 'registry', 'package-feed', 'kubernetes', 'ssh', 'generic'));
