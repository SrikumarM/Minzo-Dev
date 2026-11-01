# ADR 0038: Deployment history is derived at read time

> Status: Accepted 2026-11-01.

The Environment page answers three questions about an environment: which version is live, what was
deployed there and who approved it, and what reached one VM resource. All three come from the tables
the scheduler already writes. No migration and no new table.

**Current version.** `GET /api/environments/{id}/current` returns one entry per pipeline that has
deployed to the environment: the live run (build number, branch, commit, requester, finish time, and
the source build of a redeploy), the artifact names it deployed, the users who approved the
environment check, and for a VM environment the "Mixed" line. The live run is the one the Dashboard
grid shows: the handler reads the same `store.CurrentDeployments` cells and filters them to the
environment, so the two screens cannot disagree ([ADR 0022](0022-roles-own-scope-robots-audit-chain-and-guide.md)
sets the Own scope rule they share: a cell shows only when the caller sees its live run). A redeploy
run deploys its source's artifacts and commit, so its entry names the artifacts of the source run
(`coalesce(redeploy_of_run_id, id)`).

**Timeline.** `GET /api/environments/{id}/deployments` keeps its rows and gains `sourceBranch`,
`sourceSha`, `redeployOfRunId`, `approvers` and `artifacts`. `approvers` are the users with an
`approve` decision on the stage's environment approval (`approvals`, `approval_decisions`, joined on
the stage and the environment), in the order they approved. The duration is the existing
`startedAt` to `finishedAt`. Visibility is unchanged: the caller's `runs.view` scope picks the runs.

**Per resource.** `GET /api/environments/{id}/resources/{resourceId}/deployments` pages the started
`lifecycle` dispatches of that resource (`dispatches.environment_resource_id`), newest first, in the
same row shape; the row's `id` is the dispatch id and its `result` is that target's own. The Resources
tab opens it from a History button on each row. A resource of another environment answers an empty
page.

**Why not a deployments table.** The decision of [TD-88](../tech-debt.md) and TD-95 stands: reading
`run_jobs` and `dispatches` through their existing indexes is fast enough until the environments list
p95 passes 100 ms. The current-version summary and the rollback candidates add two more read-time
scans of one environment's history, recorded as TD-255. When the table is written on completion, its
backfill follows the TD-100 rule (batches outside the schema transaction), and all four rows close
together.

**Permission.** The three routes need `environments.view`, as the existing timeline does. They add
no permission.
