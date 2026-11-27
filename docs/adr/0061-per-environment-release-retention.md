# ADR 0061: Keep the newest N releases of each environment

> Status: Proposed 2026-11-27. Builds on [ADR 0037](0037-database-held-retention-policy-and-leader-pruner.md) (the database-held retention policy and the run pruner), [ADR 0026](0026-stage-attempts-retention-leases-structured-job-logs-and-new-pipeline-wizard.md) (retention leases) and [artifacts-and-redeploy.md#retention-leases](../artifacts-and-redeploy.md#retention-leases) (the lease model the screen and the pruner share).

**Status:** Proposed (2026-11-27)

## Context

### What happened

A production release was deployed. Weeks later an audit asked who triggered it and wanted its timeline and details. By then the run was gone: the whole run row, its history and its artifacts had been deleted by retention, so the delivery story was lost. The operator could have kept it with a pin (`POST /api/runs/{id}/leases`), but pinning is a manual step that is easy to forget at the moment of release, and nobody thinks to pin a build until they need it.

### Why it was deleted — the logic that is missing today

Retention keeps a run only while some rule protects it. The rules that exist ([artifacts-and-redeploy.md#retention-leases](../artifacts-and-redeploy.md#retention-leases)) are:

- **Policy, per pipeline** (ADR 0037): `keep_runs` (the newest N runs of a pipeline) and `keep_days` (younger than D days). These are per **pipeline**, never per environment. A run is deleted only when it is outside *both* limits that are set.
- **Leases, the reasons a run is kept**, computed by one shared query (`store.derivedLeases` in `store/leases.go`):
  - `pin` — a manual, never-expiring `run_leases` row.
  - `environment` — **the single newest run** whose deployments to an environment all passed. This is the only per-environment protection, and it keeps **exactly one** run per environment (`DISTINCT ON (pipeline_id, environment) … ORDER BY … run_id DESC`).
  - `redeploy_source`, `pinned_resource`, `recent` (the newest `MZ_ARTIFACT_KEEP_RUNS` successful runs of a pipeline, artifacts only).

So the production release was protected only while it was the **current** deployment (the `environment` lease, N = 1). As soon as a newer build deployed to production, the old release lost that lease. It then fell past `keep_days` (60) and was not among the pipeline's newest `keep_runs`, and it had no pin — so the run pruner (`retention/runs.go`) deleted the whole row.

**The gap, stated precisely:** there is no "keep the newest *N* releases of an environment." Per-environment history retention is hard-wired to N = 1 (the current deployment). N is not configurable, not per project, and does not cover the second-newest release — the one the audit needed. This is the missing logic. [TD-88](../tech-debt.md#register) already notes the current-deployment query recomputes per call; this ADR extends that same area.

### Requirements (from the operator)

- Keep **at least N** releases of an environment — history (who triggered, timeline, details) **and** artifacts — regardless of age.
- **User-configurable**, nothing hardcoded. Example: "production keeps the newest 2 releases."
- **Per project, per environment**, with **several conditions** (e.g. production keeps 2, staging keeps 0). Not one global number.
- Survive the time-based prune: a kept release stays even past the 30/60-day policy.

## Decision

Add one new **derived lease**, `environment_keep`, configured by a per-environment number that inherits through project and global defaults. Because every pruner and the run page read the *same* `derivedLeases` query, one new lease protects run history **and** artifacts at once, and the retention banner explains it — no second rule to keep in sync.

### 1. Where N is configured — `keep_releases`, inherited at three levels

The `environments` table is already one row per environment per project (migration 0002, with `is_production` and `position` from 0039). Add a nullable count to it, plus defaults at the project and global level so an operator sets the common case once:

```sql
-- migration 00NN_environment_release_retention.sql
ALTER TABLE environments ADD COLUMN keep_releases integer
  CHECK (keep_releases IS NULL OR keep_releases BETWEEN 0 AND 1000);
-- project- and global-level defaults for production environments live on the
-- existing retention_policies row (NULL inherits; 0 means "no per-environment keep"):
ALTER TABLE retention_policies ADD COLUMN keep_prod_releases integer
  CHECK (keep_prod_releases IS NULL OR keep_prod_releases BETWEEN 0 AND 1000);
```

Resolution mirrors `store.EffectivePolicy` (ADR 0037): for an environment, the effective N is the first non-NULL of

1. `environments.keep_releases` (this environment, any environment), else
2. `retention_policies.keep_prod_releases` at the **project** level **if the environment `is_production`**, else
3. `retention_policies.keep_prod_releases` at the **global** level if `is_production`, else
4. the built-in default **1** (today's behaviour: keep the current deployment).

`NULL` inherits; `0` means "keep nothing beyond what other leases keep" (an operator can switch a noisy non-prod environment off); a positive number keeps that many. Keeping the built-in floor at 1 means an upgraded server behaves exactly as before until someone raises it — no release is suddenly dropped, and none is suddenly kept.

This satisfies "per project, multiple conditions" without a hardcoded list: each environment row is its own condition, and the production default covers "all prod environments" in one setting.

### 2. The new lease — one query, both pruners

Extend `store/leases.go` `derivedLeases` with a kind `environment_keep`: per `(pipeline_id, environment)`, rank the runs whose started deployment jobs to that environment all passed by `run_id DESC`, and keep the newest `effective N`:

```sql
-- sketch; folded into the existing derivedLeases CTE so it runs once
SELECT run_id FROM (
  SELECT rj.run_id,
         row_number() OVER (PARTITION BY r.pipeline_id, rj.environment
                            ORDER BY r.run_id DESC) AS rn,
         env_keep(r.pipeline_id, rj.environment) AS keep   -- resolved N
  FROM run_jobs rj JOIN runs r ON r.id = rj.run_id
  WHERE rj.kind = 'deployment'
  GROUP BY r.id, rj.environment
  HAVING bool_and(rj.result IN ('Succeeded','SucceededWithIssues'))
) ranked
WHERE rn <= keep;
```

Today's `environment` lease (DISTINCT ON, N = 1) becomes the `rn <= keep` case with `keep >= 1`, so the current deployment is always included and the two are one mechanism. The run page shows the reason as **"One of the N newest releases to `<environment>`"**.

Because `derivedLeases` is the shared source:

- **Run history** is kept: `store.RetentionCandidates` excludes runs in the `blocked` set (which is this query), so the run pruner never deletes a kept release's row ([retention/runs.go](../../deploy/server/internal/server/retention/runs.go)).
- **Artifacts** are kept: `store.PruneCandidates` uses the same blocked set, so the artifact age pruner (`MZ_ARTIFACT_RETENTION_DAYS`) leaves a kept release's artifacts alone regardless of age ([store/prune.go](../../deploy/server/internal/server/store/prune.go)).
- **The banner cannot lie**: the leases route and both pruners run the one query, as ADR 0026 requires. A test runs the pruner and the lease list over the same data.

A lease is an **absolute** keep — it overrides `keep_days` and `keep_runs`. That is the whole point: the second-newest prod release is kept even at 90 days, when both time and count limits would otherwise remove it.

### 3. API and permissions

- `keep_releases` is set on the environment through the existing environment settings route; reuse `environments.edit` (no new permission). The production defaults (`keep_prod_releases`) join the retention policy body at `PUT /api/projects/{p}/retention` (project, `retention.edit`) and `PUT /api/retention/default` (global, `retention.defaults.edit`).
- `GET /api/runs/{id}/leases` gains the `environment_keep` kind in its existing list; no new route.
- Every change to `keep_releases` / `keep_prod_releases` is audited through the handler that already writes `retention.update` / the environment's audit row.

### 4. UI

- **Environment settings:** a "Keep releases" number field per environment, with help: "Keep this many of the newest passing releases to this environment — their history and artifacts are kept even past the time limit." Empty = inherit; 0 = off.
- **Retention screens** (project and Administration defaults): a "Production environments keep" number, so one setting covers every production environment.
- **Run retention banner** ([web/src/screens/run/Retention.jsx](../../deploy/server/web/src/screens/run/Retention.jsx)): list the new reason. The `KEPT` string that enumerates exemptions ([screens/Retention.jsx:22](../../deploy/server/web/src/screens/Retention.jsx)) gains it.

All with existing components (shared policy form, `Field`, number input).

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| A separate `environment_retention_rules` table matching environments by name or `is_production` glob | High | More expressive ("all envs matching `prod-*` keep 3") but a second config surface and resolver, and the `environments` row already is the per-environment record. The column + production default covers the stated need. Revisit if rules must span environments that do not yet exist. |
| Make the operator pin every release | Low | This is today's behaviour and is exactly what failed: a manual step forgotten at release time. The point is to make the common case automatic. Pins stay for the ad-hoc "keep this one forever." |
| A new standalone pruner for per-environment history | High | Would duplicate the delete path and could disagree with the lease banner and the artifact pruner (the two would diverge — history kept, artifacts gone, or the reverse). Plugging into `derivedLeases` reuses one rule for all three readers. |
| Keep by age per environment ("prod releases live 180 days") instead of by count | Medium | Does not bound storage and does not answer "always have the last 2 to compare/audit." Count is what the operator asked for; age is already the policy's job. |

## Consequences

**Easier:** the last N releases of each environment — the delivery story and the artifacts — survive automatically, so an audit weeks later still finds who triggered what. One number per environment, no pinning discipline.

**Harder / to watch:**

- **Storage.** Keeping more releases keeps their artifacts. The number is the operator's lever; the usage panel (ADR 0037) shows the cost, and `MZ_ARTIFACT_KEEP_RUNS` / the age pruner still trim everything a lease does not hold.
- **Query cost.** Ranking passing deployments per `(pipeline, environment)` extends the derived-lease query that [TD-88](../tech-debt.md#register) already flags as recomputed per call. Add an index on `run_jobs (environment, run_id) WHERE kind='deployment'`; land the planned current-deployment row (TD-88) if the lease query's p95 crosses 100 ms.
- **"Release" is defined once:** a run whose started deployment jobs to that environment all passed (same test as the current `environment` lease). A failed deploy is not a release; a redeploy that deploys to the environment is (and its source build is separately kept by `redeploy_source`).
- **Edge cases:** N greater than the number of releases keeps all of them; N = 0 drops back to the other leases (including `recent` for artifacts); the current deployment is always kept because it is rank 1.

## Tech-debt opened/closed

- Opens: **TD** — "per-environment keep is by count only; add an age variant if an operator asks." Minor.
- Relates: **TD-88** (current-deployment recomputation) — this ADR adds load to the same query; fix together.
- Does **not** change `MZ_ARTIFACT_*` or `keep_runs`/`keep_days` meaning.

## Documentation to update

- [artifacts-and-redeploy.md#retention-leases](../artifacts-and-redeploy.md#retention-leases) — add the `environment_keep` kind to the lease table and priority order (after `environment`).
- [configuration.md](../../deploy/server/docs/configuration.md) — the retention policy section: the new `keep_prod_releases` default and `keep_releases` per environment (re-copy into `deploy/server/docs/`, `diff -q`).
- [web-ui.md](../web-ui.md) — environment settings and the Retention sections.
- [rbac.md](../rbac.md) — note no new permission (reuses `environments.edit` / `retention.edit` / `retention.defaults.edit`).
- [tech-debt.md](../tech-debt.md) — the new TD row and the TD-88 cross-reference.

## Verification (when built)

- A test that seeds a pipeline deploying to `prod` three times, sets `keep_releases = 2`, runs the run pruner and the artifact pruner past `keep_days`, and asserts the **newest two** prod releases keep their row *and* their artifacts and the third is gone.
- A test that the leases route and the pruner agree on the `environment_keep` runs over the same data (the ADR 0026 shared-rule test, extended).
- A migration test that a pre-upgrade server keeps behaving as N = 1 until `keep_releases`/`keep_prod_releases` is set.
