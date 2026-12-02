-- SPDX-License-Identifier: Apache-2.0
--
-- The cloud connection kind (design/cloud-tasks-plan.md): one connection kind for AWS, Azure and
-- OCI, told apart by a provider column chosen when the connection is made. CloudCommand and
-- CloudCli read it. The provider is never sniffed from the credentials or a YAML input; it is this
-- stored column, so a pipeline cannot hand one provider's secret to another provider's CLI.

-- Replacing the check scans connections under a brief lock; fail the migration (the server exits
-- and is restarted) rather than queue every reader behind a wait.
SET LOCAL lock_timeout = '10s';

ALTER TABLE connections DROP CONSTRAINT connections_kind_check,
	ADD CONSTRAINT connections_kind_check
		CHECK (kind IN ('github', 'gitlab', 'ms-git-repos', 'generic-git', 'registry', 'package-feed', 'kubernetes', 'ssh', 'generic', 'cloud'));

ALTER TABLE connections
	ADD COLUMN provider text,
	ADD COLUMN default_region text,
	-- A provider is one of the three supported values, or absent.
	ADD CONSTRAINT connections_provider_check CHECK (provider IS NULL OR provider IN ('aws', 'azure', 'oci')),
	-- A cloud connection carries a provider; no other kind does. Every existing (non-cloud) row
	-- keeps provider NULL and satisfies this.
	ADD CONSTRAINT connections_cloud_provider_check CHECK ((kind = 'cloud') = (provider IS NOT NULL));
