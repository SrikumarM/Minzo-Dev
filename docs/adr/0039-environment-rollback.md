# ADR 0039: Rollback is a redeploy of an earlier successful deployment

> Status: Accepted 2026-11-01.

"Roll back" on the Environment page redeploys an earlier version of one pipeline. It adds no new
deployment mechanism: it creates a redeploy run of the target run through the existing redeploy path
and guard ([ADR 0005](0005-redeploy-guard-plan-rewrite.md) and
[ADR 0017](0017-artifact-records-resolve-and-redeploy-runs.md)), so the pruned-artifact, pull request,
disabled-pipeline and plan-version rules, the environment checks and approvals, and the locks apply
as to any redeploy.

**Choice: a rollback route, not a UI call to `POST /api/runs/{id}/redeploy`.** The UI could call the
redeploy route with the run it picked. That would leave the audit log with a plain `run.redeploy`,
would trust the browser's claim that the run ever deployed to this environment, and would not record
which version was replaced. `POST /api/environments/{id}/rollback` costs one handler: it resolves the
target on the server, validates it, then calls the same `Server.redeploy` helper that
`POST /api/runs/{id}/redeploy` calls.

**Request.** `{"pipelineId": n, "runId": n}`. `pipelineId` names the pipeline to roll back, since an
environment can receive several. `runId` is optional: the default target is the newest earlier
successful deployment of that pipeline to the environment whose source run differs from the live
one. The response is `201` with the new run, as the redeploy route answers.

**Validation.** The target must be among the rollback candidates of the environment
(`store.RollbackCandidates`): a run of the pipeline, ended Succeeded, not a pull request run, whose
started deployment jobs to the environment all passed. A redeploy run is a candidate under its
source run, since only a source can be redeployed. Anything else answers `422` ("did not deploy
successfully to the environment"). The live version answers `409`, as does a pipeline with nothing
live there or nothing earlier to go back to. The candidates are read under the caller's `runs.view`
scope, so a run the caller cannot see is `422`, and the source run must also pass the Own-scope
check of `runs.redeploy`.

**Permission.** `runs.redeploy`, judged in the project, as for a redeploy. The environment must also
be visible (`environments.view`). A caller with `runs.redeploy` at Own scope can roll back only to
runs they own (`403 own_scope`). No new permission.

**Audit.** One transaction writes the run, the existing `run.redeploy` row and an
`environment.rollback` row: target type `environment`, data `project`, `environment`, `pipeline`,
`fromRunId`, `fromBuildNumber` (the live version), `toRunId`, `toBuildNumber` (the redeployed run),
`runId` and `buildNumber` (the new run).

**Live version after a rollback.** The new run is not live until its deployment jobs pass; then it
is the live version, and its source is what the next rollback excludes. A second rollback therefore
goes to the run the first one replaced, not to the redeploy's own source.

**Known limits** (TD-256, TD-257). A redeploy runs every deployment job of the target run, so a run
that deployed to two environments redeploys both. The default target is the newest candidate even
when its artifacts were pruned; the guard answers `409` and the user picks an older row of the
timeline.

**UI.** The Current version table has a Roll back button per pipeline, and each successful row of
the timeline has "Roll back to this". Both open a dialog that names the current version and the
version to return to, then open the new run.
