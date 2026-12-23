# Runbook: go back to a previous build

> Status: redeploy and the Environment page's **Roll back** were removed on 2026-12-09. To go back,
> rerun the deploy stage of the earlier run (`POST /api/runs/{id}/stages/{name}/rerun`, since M14e).
> The web UI does this from the run page's stage cards; the API calls are shown too.

Use this runbook to put an environment back on the exact artifacts of an earlier successful run, without rebuilding. You rerun that run's deploy stage: the same run gets a new attempt, keeps its id, and deploys its own stored artifacts again. The procedure covers the rerun, the approval, and the checks that prove the right package was deployed.

Background: [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md#part-2-deploying-an-earlier-build-again), [../environments-and-approvals.md](../environments-and-approvals.md#reruns), [../deployment-strategies.md](../deployment-strategies.md).

## When to use

- A release caused an incident and you know the last good build.
- A rolling deployment halted and left the fleet on mixed versions. You want every target on one version.
- A fix-forward failed and you need a known-good build back.

Do **not** use it to deploy new code (queue a normal run), or for a run whose inputs retention removed.

## Prerequisites and access

- The `runs.rerun` permission in the run's project. At Own scope it covers only runs you requested or whose pipeline you created.
- A **second person** who can approve the target environment. The approval's requester is the run's original requester, not you, so the server may let you approve your own rerun. Do not.
- The earlier run:
  - completed, with no other rerun of it in progress
  - its deploy stage ended `Succeeded`, `SucceededWithIssues`, `Failed` or `Canceled` (a `Skipped` stage cannot be rerun)
  - its inputs still present: no artifact pruned and no logs purged in the stages the deploy stage reads from. A pinned run keeps both
  - template commits it pinned still on the git host or the server's mirror
- Every target agent of the environment is online. An enabled offline target fails the job before batch 1, unless the deployment sets `offlineTargets: skip`, which leaves it on the build it has.
- For the API path: an API token in `MZ_API_TOKEN`.

## Steps

1. **Find the earlier run.** In the UI, open **Pipelines**, then the pipeline, then **Runs**. Pick the last run that deployed successfully to the environment before the incident. The Environment page's **Deployments** tab lists them. Note its run id (example: `1180`), its build number and the name of its deploy stage (example: `Deploy_production`).

2. **Check the run.**

   ```bash
   curl -sS https://ci.example.internal/api/runs/1180 \
     -H "Authorization: Bearer $MZ_API_TOKEN"
   ```

   Confirm `"status": "completed"`, and that `artifacts` lists the package (for example `drop`) with a `sha256` and `"pruned": false`. Note the sha256 and the `attempt`.

   Then check that the stage can be rerun:

   ```bash
   curl -sS https://ci.example.internal/api/runs/1180/timeline \
     -H "Authorization: Bearer $MZ_API_TOKEN"
   ```

   The deploy stage must have no `rerunBlocked`. When it has one, retention removed an input: pick another run ([Escalation](#escalation)).

3. **Check the deploy hook's downloads.** A rerun runs the stage as its Plan wrote it. A download that picks its run by rule (`latest`, `latestFromBranch`) takes today's newest run, not run 1180. When the deploy hook downloads that way, stop and ask the template owners ([Escalation](#escalation)). Variable groups are read when the jobs start, so the rerun uses their current values; check that they still suit the old build.

4. **Check the targets.** Open **Environments**, then the environment (for example `production`), then **Resources**. Every resource the deployment selects must show `idle` or `busy`. If one is `offline`, follow [agent-lost-during-deployment.md](agent-lost-during-deployment.md) first.

5. **Announce.** Post in the release channel or change ticket: environment, build number, reason.

6. **Start the rerun.** In the UI, open run 1180 and expand the deploy stage's card. Click **Rerun Stage**, or **Rerun just this stage** when another stage depends on it. Or call the API, with the stage name in the Plan's letter case:

   ```bash
   curl -sS -X POST https://ci.example.internal/api/runs/1180/stages/Deploy_production/rerun \
     -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo" \
     -H "Content-Type: application/json" -d '{"mode": "stage"}'
   ```

   ```json
   {"id": 1180, "status": "running", "attempt": 2, "stage": {"name": "Deploy_production", "attempt": 2}, "cascaded": []}
   ```

   The run keeps id `1180`; its `attempt` rose by one. A `409` carries a `code` that names the rule broken ([../api/rest.md](../api/rest.md#post-apirunsidstagesnamererun)).

7. **Watch the stage start.** Only the rerun stage runs, plus any dependent stage that was `Skipped`. The run page header shows **Attempt 2**. A stage for a gated environment stops at **Pending Approval**.

8. **Get the approval.** Ask the second approver to follow [approve-production-release.md](approve-production-release.md). A rerun always asks for a new approval, even when the earlier attempt was approved.

9. **Watch the batches.** In the run's dispatch grid, follow the batches. In each target, the `deploy` hook starts with the step **Download artifacts**. It downloads run `1180`'s artifacts and checks each archive against the sha256 stored for it; on a mismatch the step fails and extracts nothing.

## Verify

- Run 1180 has `attempt` one higher than in step 2, and the environment's **Deployments** timeline lists the new deployment of run 1180. In an environment without VM or pool resources, **Current version** may still name the newer run, because it takes the newest run by id.
- Run 1180 is pinned (**Retain** on the run page), so retention keeps its artifacts and logs while it is live.
- The **Download artifacts** step of every target succeeded. It extracts only an archive whose sha256 equals the one `GET /api/runs/1180` lists, the value noted in step 2. Its log names the run and the sha256: `Downloaded 12 files of the artifact drop of run 1180 (sha256 …) to …`.
- Every target is `Succeeded`, and `on.success` ran on each one.
- The `postRouteTraffic` health checks passed, and the application reports the old version.

## Rollback

- **The rerun halted.** `on.failure` ran on the failed targets. Earlier batches run the earlier build; skipped batches keep what they had. Fix the failing target, then rerun the stage again (**Rerun failed jobs** or **Rerun all jobs**).
- **Go back to the build you replaced.** Rerun the deploy stage of that newer run, if its inputs are still present.
- **Stop a rerun that has not started deploying** (for example while it waits for approval or the lock):

  ```bash
  curl -sS -X POST https://ci.example.internal/api/runs/1180/cancel \
    -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo"
  ```

## Escalation

| Situation | Escalate to |
|---|---|
| `409 inputs_gone`, or the Rerun buttons are disabled: retention pruned an artifact or purged logs the stage reads | Pick another run. If every good run lost its inputs: platform admin (log and artifact retention on Organization preferences > Housekeeping, and the production environment's **Keep releases**). Pin release runs from now on |
| `409 rerun_in_progress` or `run_not_finished` | Wait for the run, or cancel the rerun in progress. One rerun at a time |
| sha256 verification fails | **Stop.** Possible tampering or storage damage. Platform admin and security. Do not work around it |
| No second approver available | Release Manager on duty, or an Admin. Do not change `allowRequester` as a shortcut: that is an audited change to a production control |
| The deploy hook downloads by `latest` or `latestFromBranch` | Template owners. A rerun would deploy today's newest build. Download from `current`, a pipeline resource or a run id |
| A checkout fails because the pinned commit of a template repository can no longer be fetched | Platform admin. The git host no longer has the pinned commit and the server's mirror lost it. Restore the commit on the host (for example push it to a tag), then rerun again |
| Contacts | TBD |
