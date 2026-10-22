# ADR 0005: Redeploy guard is a server-side plan rewrite

> Status: implemented in milestone M9 (`internal/server/runs`, `internal/server/scheduler`,
> `internal/server/api`), with the refinements of
> [ADR 0017](0017-artifact-records-resolve-and-redeploy-runs.md). Environment checks on a
> redeploy (step 7) run since M10 ([ADR 0018](0018-environment-checks-approvals-and-locks.md)).

This record explains how a redeploy of a historic run is guaranteed to deploy the stored package
without building or checking out app source. It is for anyone working on redeploy, the scheduler
or templates.

**Status:** Accepted (2026-10-20)

## Context

- Rolling back by rebuilding an old commit produces a different binary and depends on the build
  environment still being the same.
- A redeploy must reuse the historic run's immutable artifacts and the same deploy and rollback
  scripts.
- Templates are written by many authors. A guard expressed only as YAML conditions (for example
  `ne(variables['Build.IsRedeploy'], 'True')`) is easy to forget or bypass.

## Decision

`POST /api/runs/{id}/redeploy` (permission `runs.redeploy`) creates a new run from the source
run's stored Plan and rewrites it on the server:

1. Require the source run to be `Succeeded` (not `SucceededWithIssues`), not a pull request run
   and not itself a redeploy, and to have artifacts, its own or in the runs its pipeline
   resources pinned, none of them pruned.
2. Copy the Plan, the pinned resources, the parameters, the queue-time variables, the branch and
   the commit. Record `redeploy_of_run_id` and set `Build.IsRedeploy = True`,
   `Build.Reason = Redeploy`, `Build.RedeployOfBuildId = <source id>`.
3. Keep only deployment jobs. Remove every `checkout: self` step from their hooks. Drop stages
   that are left empty.
4. Prune each stage's and each job's `dependsOn` to the stages and jobs that remain, so
   `succeeded()` does not skip them. A dependency on a removed stage or job is replaced by what
   that one depended on, so the remaining ones keep their order.
5. Point `current` downloads, `ArtifactDownload@1` and the deploy-hook auto-download alike, at
   the source run's artifacts. M9 does this on the server when a download resolves its run, not
   by rewriting download steps (ADR 0017).
6. Keep template-repo checkouts at the source run's pinned SHA (open item O3, settled in M9 for
   this option). The server fetches each pinned commit onto the mirror before it creates the run.
7. Environment checks still apply: approval, branch control against the source branch, lock
   (since M10).

Unit tests (`TestRewriteForRedeploy`) assert that a redeploy plan has no non-deployment job, no
`checkout: self`, no empty stage, and no `dependsOn` on a removed stage or job. Details:
[artifacts-and-redeploy.md](../artifacts-and-redeploy.md).


## Alternatives considered

| Alternative | Why rejected |
|---|---|
| YAML conditions on `Build.IsRedeploy` only | Bypassable and easy to forget. Kept as an optional "belt" in templates. |
| Re-run the old run unchanged | Would rebuild from source and produce a different package. |
| A separate release pipeline per app | Duplicates deploy logic; two definitions to keep in sync. |
| "Zero git on redeploy" (scripts published as an artifact) | Requires every template to publish its scripts. Kept as the alternative in O3. |

## Consequences

**Positive**

- Templates cannot bypass the guard; it is applied after compilation.
- The historic package is deployed with the historic deploy and rollback scripts.
- Approvals and other checks are required again for the redeploy (since M10).

**Negative**

- Depends on the stored Plan format staying readable across server versions.
- Depends on the pinned template-repo SHA still existing on the mirror or the git host (O3).
  Mirrors are never garbage collected ([TD-41](../tech-debt.md#register)); when neither has the
  commit, the redeploy request fails with `409 conflict` before the run is created.
- Deployment jobs that read build-stage outputs or results see `''`, because the redeploy copies
  no outputs of removed stages. A status function that names a removed stage is `false`.
- A redeploy in which every deployment job was skipped ends `Failed`: "nothing was deployed:
  every deployment job was skipped".

## Revisit when

- O3 is decided in favour of zero git on redeploy.
- The Plan format gets a breaking version change.
