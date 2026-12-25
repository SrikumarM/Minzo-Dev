-- SPDX-License-Identifier: Apache-2.0
--
-- Batch Gated: the winrm connection kind, a Windows machine's winrm://host[:port] with a username
-- and password, its Windows authentication, HTTPS or HTTP, and an optional certificate thumbprint,
-- which the remote-login tasks RemotePowerShell and RemoteWindowsFileCopy read like an ssh
-- connection.

-- Replacing the check scans connections under a brief lock; fail the migration (the server exits
-- and is restarted) rather than queue every reader behind a wait.
SET LOCAL lock_timeout = '10s';

ALTER TABLE connections DROP CONSTRAINT connections_kind_check,
	ADD CONSTRAINT connections_kind_check
		CHECK (kind IN ('github', 'gitlab', 'ms-git-repos', 'generic-git', 'registry', 'package-feed', 'kubernetes', 'ssh', 'winrm', 'generic', 'cloud'));
