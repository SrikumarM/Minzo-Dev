-- SPDX-License-Identifier: Apache-2.0
--
-- run_jobs_deployment_env_idx (0046) indexes the same columns under the same condition as
-- run_jobs_environment_idx (0010), so every change of a deployment job wrote both.

SET LOCAL lock_timeout = '10s';

DROP INDEX IF EXISTS run_jobs_deployment_env_idx;
