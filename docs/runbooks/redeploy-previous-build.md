# Runbook: redeploy a previous build

> Status: the redeploy is implemented in milestone M9 (`POST /api/runs/{id}/redeploy`), and its
> environment checks and approval in M10. The web UI has a **Redeploy** button on the run page;
> the API calls are shown too.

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
  - result `Succeeded` (`SucceededWithIssues` is refused)
  - a build run: not a pull request run, and not itself a redeploy (redeploy the original build instead)
  - artifacts still present (not pruned by retention), its own or in the runs its pipeline resources pinned
  - template commits it pinned still on the git host or the server's mirror
- Every target agent of the environment is online. An enabled offline target fails the job before batch 1.
- For the API path: an API token in `MZ_API_TOKEN`.

## Steps

1. **Find the source run.** In the UI, open **Pipelines**, then the pipeline, then **Runs**. Pick the last run that is `Succeeded` on the release branch and was deployed to the environment before the incident. Note its run id (example: `1180`) and build number.

2. **Check the source run.**

   ```bash
   curl -sS https://ci.example.internal/api/runs/1180 \
     -H "Authorization: Bearer $MZ_API_TOKEN"
   ```

   Confirm `"result": "Succeeded"`, `"isRedeploy": false`, `"pullRequest": null`, and that `artifacts` lists the package (for example `drop`) with a `sha256` and `"pruned": false`. Note the sha256.

3. **Check the targets.** Open **Environments**, then the environment (for example `production`), then **Resources**. Every resource the deployment selects must show `idle` or `busy`. If one is `offline`, follow [agent-lost-during-deployment.md](agent-lost-during-deployment.md) first.

4. **Announce.** Post in the release channel or change ticket: environment, source build number, reason.

5. **Start the redeploy.** In the UI, open run 1180 and click **Redeploy**. Or call the API:

   ```bash
   curl -sS -X POST https://ci.example.internal/api/runs/1180/redeploy \
     -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo"
   ```

   ```json
   {"id": 1240, "buildNumber": "20261022.4", "status": "queued", "reason": "Redeploy", "isRedeploy": true, "redeployOfRunId": 1180}
   ```

   Note the new run id (`1240`). The redeploy has its own build number; the deployed build is run `1180`. A second request makes a second run, so send it once. A `409 conflict` names the rule the source run breaks ([../api/rest.md](../api/rest.md#post-apirunsidredeploy)).

6. **Watch the run start.** The stage graph has no build stage. Deploy stages start without waiting for a build. Stages for gated environments stop at **Pending Approval**.

7. **Get the approval.** You asked for the redeploy, so you are its requester and cannot approve it unless the check sets `allowRequester: true`. Ask the second approver to follow [approve-production-release.md](approve-production-release.md). The run page header shows "Redeploy of" with the source build.

8. **Watch the batches.** In the run's dispatch grid, follow the batches. In each target, the `deploy` hook starts with the step **Download artifacts**. It downloads run `1180`'s artifacts and checks each archive against the sha256 stored for it; on a mismatch the step fails and extracts nothing.

## Verify

- Run 1240 has `isRedeploy: true`. Its logs show `Build.Reason` = `Redeploy` and `Build.RedeployOfBuildId` = `1180`.
- The timeline has no build stage and no `checkout: self` step.
- The **Download artifacts** step of every target succeeded. It extracts only an archive whose sha256 equals the one `GET /api/runs/1180` lists, the value noted in step 2. Its log names the run and the sha256: `Downloaded 12 files of the artifact drop of run 1180 (sha256 …) to …`.
- Every target is `Succeeded`, and `on.success` ran on each one.
- The `postRouteTraffic` health checks passed, and the application reports the old version.

## Rollback

- **The redeploy halted.** `on.failure` ran on the failed targets. Earlier batches run the redeployed build; skipped batches keep what they had. Fix the failing target, then redeploy run 1180 again.
- **Go back to the build you replaced.** Redeploy that newer run, if it is `Succeeded` and still has artifacts.
- **Stop a redeploy that has not started deploying** (for example while it waits for approval or the lock):

  ```bash
  curl -sS -X POST https://ci.example.internal/api/runs/1240/cancel \
    -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo"
  ```

## Escalation

| Situation | Escalate to |
|---|---|
| `409 conflict` on the redeploy: source not `Succeeded`, a pull request run, a redeploy, no artifacts, or an artifact pruned | Pick another run, or the run the message names. If every good run was pruned: platform admin (`MZ_ARTIFACT_RETENTION_DAYS`, `MZ_ARTIFACT_KEEP_RUNS`) |
| sha256 verification fails | **Stop.** Possible tampering or storage damage. Platform admin and security. Do not work around it |
| No second approver available | Release Manager on duty, or an Admin. Do not change `allowRequester` as a shortcut: that is an audited change to a production control |
| Deploy step fails because a variable that came from the build stage is empty | Template owners. A redeploy removes the build stage, so its output variables read as `''`; deploy inputs must come from the artifact or from parameters. See [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md#what-still-runs) |
| The redeploy run ends `Failed` with "nothing was deployed: every deployment job was skipped" | Template owners. A deploy stage condition reads a removed build stage, for example `eq(dependencies.Build.result, 'Succeeded')`. Use `succeeded()` or a condition that does not name the build stage |
| A download step fails with "a redeploy deploys only pinned bytes" | Template owners. A redeploy refuses `latest` and `latestFromBranch` downloads; use `current`, a pipeline resource or a run id |
| `409 conflict`: "the commit … of repository '…' can no longer be fetched" | Platform admin. The git host no longer has the pinned template commit and the server's mirror lost it. Restore the commit on the host (for example push it to a tag), then redeploy again |
| Contacts | TBD |
