# Runbook: approve a production release

> Status: the approval, its rules and the lock are implemented in milestone M10. Since M14b the web UI decides approvals on the run page: the Dashboard lists the approvals waiting for you, and the run page's banner opens the review panel ([web-ui.md](../web-ui.md#7-approvals-on-the-run-page)). Without the web UI, find the approval with `GET /api/approvals?decidable=true` and use the API calls below.

Use this runbook when a run waits in **Pending Approval** for the production environment. It lists what to check before you click **Approve**, how to reject, and what to do after.

Background: [../environments-and-approvals.md](../environments-and-approvals.md), [../rbac.md](../rbac.md).

A stage can also wait for the approval of a secure file it uses ([checks on secure files](../environments-and-approvals.md#checks-on-secure-files)). It shows in the same **Approvals** inbox, named after the file, and is decided the same way.

## When to use

- The **Dashboard** sidebar item shows a count, and its **Waiting for your review** tab lists an approval for `production`.
- A requester asks you to release a run that is in "Pending Approval".

## Prerequisites and access

- The `approvals.decide` permission, and `approvals.view` to see the approval: Release Manager or Admin, globally or in this project.
- One of your roles, held globally or in this project, is listed in the check's `approverRoles`, or your username in `approverUsers`.
- You did **not** queue this run, or rerun it, yourself, unless the check sets `allowRequester: true`. A run started by a push or another trigger has no requester, so the server cannot refuse you there: do not approve the release of your own push. A rerun keeps the run's original requester, so the server cannot refuse the user who clicked Rerun either: do not approve a rerun you started.
- Access to the change record that the check's instructions ask for (for example the CAB ticket).

## Steps

1. **Open the run.** In the SPA, open the **Dashboard**, its **Waiting for your review** tab, and click the approval, or open the run from the requester's link. The banner at the top says "1 approval needs your review before this run can continue to production". Click **Review**: the "Waiting for review" panel shows the check's **instructions**, for example "Check the change ticket before releasing to production", the progress and the expiry time.

2. **Review the run.** On the run page, check:

   | Check | Where |
   |---|---|
   | Build number, branch and commit are the ones in the change record | Run header |
   | Changes since the last production release are the expected ones | Git host compare view between the two commits |
   | The build stage `Succeeded` and the artifacts are present | Stage graph (artifact count), Summary, Artifacts |
   | Staging finished and `Succeeded`. In the example pipelines, staging and production both depend only on the build, so staging can still be running | Stage graph |
   | For a rerun (**Attempt N** in the header), the run is the build you intend to deploy again | Run header |
   | The change window is open and the ticket is approved | Change system |
   | Every production target agent is online (status `idle` or `busy`). An `offline` one fails the job at once, unless the deployment sets `offlineTargets: skip`: then it is left out and the job ends `SucceededWithIssues` at best | Environments, production, Resources tab |
   | Another deployment holds the environment lock. After approval this run waits for it | Environments, production, Deployments tab |

3. **Approve.** In the review panel, add a comment with the ticket id and click **Approve**. Or use the API:

   ```bash
   curl -sS -X POST https://ci.example.internal/api/approvals/512/approve \
     -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo" \
     -H "Content-Type: application/json" \
     -d '{"comment": "CAB-2291 approved. Releasing 20261020.3."}'
   ```

4. **More approvals.** If the panel shows "1 of 2", ask the next approver. The stage card shows the stage as waiting until the last approval.

5. **Watch the start.** Within about 2 s the stage leaves "Pending Approval". It may wait for the environment lock (`waitingReason: lock`, git status `Waiting for lock: production`), then it runs. Follow the first batch in the dispatch grid.

6. **Or reject.** If anything is wrong, write the reason in the comment box and click **Reject**; a reject without a comment is refused. The stage fails and so does the run. To try again, queue a new run, or rerun the failed stage of this one: a rerun asks for a new approval.

   ```bash
   curl -sS -X POST https://ci.example.internal/api/approvals/512/reject \
     -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo" \
     -H "Content-Type: application/json" \
     -d '{"comment": "CAB-2291 not approved yet."}'
   ```

## Verify

- The review panel lists the approval under the decided ones as approved, with your name, the time and your comment.
- The audit log has an `approval.approve` entry with your user and comment.
- The stage is `running`, batches progress, and the `postRouteTraffic` health checks pass.
- The run ends `Succeeded`.

## Rollback

- **Before deployment starts** (the stage waits for the lock): cancel the run. This needs `runs.cancel`. A lock wait has no timeout of its own: it ends when the holding run's stage finishes or that run is canceled. A holding run whose job still waits in the queue for an agent keeps the lock until it is canceled (TD-48), so cancel the run that holds the stage.

  ```bash
  curl -sS -X POST https://ci.example.internal/api/runs/1234/cancel \
    -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo"
  ```

- **During deployment:** cancel the run the same way. Running dispatches receive the cancel flag in their next heartbeat. Check the dispatch grid afterwards: no new `on.failure` hook starts after a cancel, so targets may be left as the cancel found them ([../deployment-strategies.md](../deployment-strategies.md#a-canceled-run)).
- **After a bad release:** rerun the deploy stage of the last good run with [redeploy-previous-build.md](redeploy-previous-build.md).
- An approval cannot be withdrawn once given.

## Escalation

| Situation | Escalate to |
|---|---|
| `403 forbidden`: you are not an approver for this environment | Another listed approver. Admins manage approver lists |
| `409 conflict`: you requested this run, you already decided, or the approval is no longer pending (for example "approval 512 is approved") | Another approver; check the approval's `status` in the panel's decided list |
| The approval is close to expiry and no approver is available | Release Manager on duty, or an Admin. After expiry the stage is skipped, cannot be rerun, and a new run is needed |
| You suspect an approval was given without authority | Security team; start from the audit log |
| Contacts | TBD |
