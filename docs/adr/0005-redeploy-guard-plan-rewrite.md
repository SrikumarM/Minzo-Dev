# ADR 0005: Redeploy guard is a server-side plan rewrite

> Status: design specification (Phase A). Not implemented yet.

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

1. Require the source run to be `Succeeded` and to have artifacts.
2. Copy the Plan, the pinned resources and the parameters. Set `is_redeploy = true` and add
   `Build.IsRedeploy = True`, `Build.Reason = Redeploy`, `Build.RedeployOfBuildId = <source id>`.
3. Keep only deployment jobs. Remove every `checkout: self` step from their hooks. Drop stages
   that are left empty.
4. Prune each stage's `dependsOn` to the remaining stages, so `succeeded()` does not skip them.
5. Point `DownloadArtifact@1 source=current` and the deploy-hook auto-download at the source
   run's artifacts.
6. Keep template-repo checkouts at the source run's pinned SHA (open item O3).
7. Environment checks still apply: approval, branch control against the source branch, lock.

Unit tests assert that a redeploy plan has no non-deployment job, no `checkout: self`, and that
every download points at the source run. Details:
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
- Approvals and other checks are required again for the redeploy.

**Negative**

- Depends on the stored Plan format staying readable across server versions.
- Depends on the pinned template-repo SHA still existing on the mirror (O3); a force-push plus
  garbage collection on the mirror would break the redeploy.
- Deployment jobs that relied on build-stage outputs see only what is still reachable after
  pruning.

## Revisit when

- O3 is decided in favour of zero git on redeploy.
- The Plan format gets a breaking version change.
