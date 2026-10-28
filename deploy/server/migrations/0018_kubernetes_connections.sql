-- SPDX-License-Identifier: Apache-2.0
--
-- Tier 3 batch T3-2 (ADR 0028): the kubernetes connection kind, a cluster's API server URL with a
-- kubeconfig, or a token and the server's CA certificate, which KubectlRun, HelmRun and
-- K8sManifest read like a registry connection.

-- Replacing the check scans connections under a brief lock; fail the migration (the server exits
-- and is restarted) rather than queue every reader behind a wait.
SET LOCAL lock_timeout = '10s';

ALTER TABLE connections DROP CONSTRAINT connections_kind_check,
	ADD CONSTRAINT connections_kind_check
		CHECK (kind IN ('github', 'gitlab', 'ms-git-repos', 'generic-git', 'registry', 'package-feed', 'kubernetes', 'generic'));
