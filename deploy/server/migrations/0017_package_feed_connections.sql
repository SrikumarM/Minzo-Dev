-- SPDX-License-Identifier: Apache-2.0
--
-- Tier 2 batch T2-4 (ADR 0028): the package-feed connection kind, an npm or NuGet feed's URL with
-- a token or a user name and password, which the feed tasks read like a registry connection.
ALTER TABLE connections DROP CONSTRAINT connections_kind_check,
	ADD CONSTRAINT connections_kind_check
		CHECK (kind IN ('github', 'gitlab', 'ms-git-repos', 'generic-git', 'registry', 'package-feed', 'generic'));
