# Runbook: redeploy a previous build

> Status: design specification (Phase A). Not implemented yet.

Use this runbook to put an environment back on the exact artifacts of an earlier successful run, without rebuilding. The procedure covers the redeploy request, the approval, and the checks that prove the right package was deployed.

Background: [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md#part-2-redeploy), [../deployment-strategies.md](../deployment-strategies.md).

## When to use

- A release caused an incident and you know the last good build.
- A rolling deployment halted and left the fleet on mixed versions. You want every target on one version.
- A fix-forward failed and you need a known-good build back.

Do **not** use it to deploy new code (queue a normal run), or for a run whose artifacts were pruned.

## Prerequisites and access

- The `runs.redeploy` permission: Release Manager or Admin, globally or in this project.
- A **second person** who can approve the target environment. With `allowRequester: false` you cannot approve your own redeploy.
- The source run:
  - result `Succeeded`
  - artifacts still present (not pruned by retention)
- Every target agent of the environment is online. An enabled offline target fails the job before batch 1.
- For the API path: an API token in `CI_API_TOKEN`.

## Steps

1. **Find the source run.** In the UI, open **Pipelines**, then the pipeline, then **Runs**. Pick the last run that is `Succeeded` on the release branch and was deployed to the environment before the incident. Note its run id (example: `1180`) and build number.

2. **Check the source run.**

   ```bash
   curl -sS https://ci.example.internal/api/runs/1180 \
     -H "Authorization: Bearer $CI_API_TOKEN"
   ```

   Confirm `"result": "Succeeded"`, and that `artifacts` lists the package (for example `drop`) with a `sha256`. Note the sha256.

3. **Check the targets.** Open **Environments**, then the environment (for example `production`), then **Resources**. Every resource the deployment selects must show `idle` or `busy`. If one is `offline`, follow [agent-lost-during-deployment.md](agent-lost-during-deployment.md) first.

4. **Announce.** Post in the release channel or change ticket: environment, source build number, reason.

5. **Start the redeploy.** In the UI, open run 1180 and click **Redeploy**. Or call the API:

   ```bash
   curl -sS -X POST https://ci.example.internal/api/runs/1180/redeploy \
     -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci"
   ```

   ```json
   {"id": 1240, "status": "queued", "reason": "Redeploy", "isRedeploy": true, "redeployOfRunId": 1180}
   ```

   Note the new run id (`1240`).

6. **Watch the run start.** The stage graph has no build stage. Deploy stages start without waiting for a build. Stages for gated environments stop at **Pending Approval**.

7. **Get the approval.** Ask the second approver to follow [approve-production-release.md](approve-production-release.md). The inbox card shows a **Redeploy** badge with the source build number.

8. **Watch the batches.** In the run's dispatch grid, follow the batches. In each target's log, the artifact download names run `1180` and passes sha256 verification.

## Verify

- Run 1240 has `isRedeploy: true`. Its logs show `Build.Reason` = `Redeploy` and `Build.RedeployOfBuildId` = `1180`.
- The timeline has no build stage and no `checkout: self` step.
- The artifact download step shows run `1180` and the sha256 noted in step 2.
- Every target is `Succeeded`, and `on.success` ran on each one.
- The `postRouteTraffic` health checks passed, and the application reports the old version.

## Rollback

- **The redeploy halted.** `on.failure` ran on the failed targets. Earlier batches run the redeployed build; skipped batches keep what they had. Fix the failing target, then redeploy run 1180 again.
- **Go back to the build you replaced.** Redeploy that newer run, if it is `Succeeded` and still has artifacts.
- **Stop a redeploy that has not started deploying** (for example while it waits for approval or the lock):

  ```bash
  curl -sS -X POST https://ci.example.internal/api/runs/1240/cancel \
    -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci"
  ```

## Escalation

| Situation | Escalate to |
|---|---|
| `409 conflict` on the redeploy: source not `Succeeded`, or no artifacts | Pick another run. If every good run was pruned: platform admin (retention settings) |
| sha256 verification fails | **Stop.** Possible tampering or storage damage. Platform admin and security. Do not work around it |
| No second approver available | Release Manager on duty, or an Admin. Do not change `allowRequester` as a shortcut: that is an audited change to a production control |
| Deploy step fails because a variable that came from the build stage is empty | Template owners. A redeploy removes the build stage, so its output variables are not set; deploy inputs must come from the artifact or from parameters. See [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md#open-items) |
| Template checkout fails on the redeploy (pinned SHA missing on the mirror) | Platform admin. See TD-04 in [../tech-debt.md](../tech-debt.md) |
| Contacts | TBD |
