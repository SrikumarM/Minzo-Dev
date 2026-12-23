# Runbook: agent lost during a deployment

> Status: agent liveness, the watchdog and the agent and resource routes are implemented in milestone M5. Deployments, `on.failure` and the halt rule are implemented in milestone M7. The run page's Jobs view shows the dispatch grid; the API equivalent is `GET /api/runs/{id}/timeline`.

Use this runbook when a target's agent stopped sending heartbeats during a deployment, or when a deployment refuses to start because a target is offline. It covers how to find the state of each target, how to finish the rollback, and how to get the environment deployable again.

Background: [../deployment-strategies.md](../deployment-strategies.md#7-agent-lost-during-a-deployment), [../agents.md](../agents.md#heartbeat-long-poll-and-the-watchdog).

## When to use

- A deployment run failed and a target dispatch shows the issue `AgentLost`.
- A deployment job failed before batch 1 with `target offline: <name>`.

How the platform reacts to a lost agent:

- No heartbeat for 45 s (`MZ_HEARTBEAT_TIMEOUT`): at the next watchdog pass, within 15 s, the agent becomes `offline`, and its running dispatch fails with `AgentLost`. After a server or database outage, or a new leader, the watchdog first waits one heartbeat timeout, so this can take longer.
- A dispatch also fails with `AgentLost` when its agent is deleted or re-registered while running it, or when the agent comes back and no longer reports a job it had started.
- Queued dispatches pinned to the agent fail with `AgentLost` once it has been offline for 5 minutes.
- The halt rule applies: later batches are skipped.
- `on.failure` is queued for the lost target, when the job defines it. It runs if the agent returns before the hook's `wait_until`: the time the hook was queued plus the job's `timeoutInMinutes` (`0` gives 360). Otherwise it is `Skipped` with the issue `AgentLost`.
- Until the agent is back, every deployment that selects this target fails before batch 1, unless it sets `offlineTargets: skip`, which leaves the target out.

## Prerequisites and access

- Read access to the run (`runs.view`).
- To change environment resources or agents: Admin (`environments.resources.edit`, `agents.edit`, `agents.delete`).
- Console or remote access to the target host through your normal operations path.
- The rollback script used by the pipeline, for example `scripts/windows/iis-standard-rollback.ps1` in the template repository, at the run's pinned template SHA.

## Steps

1. **Read the dispatch grid.** Open the run, then the deployment stage, then the dispatch grid. Note:
   - the lost target (resource and agent name) and its batch number
   - targets that `Succeeded`: they run the **new** version
   - targets that were `Skipped`: they run the **old** version
   - the state of the lost target's `on.failure` dispatch: `queued` (waiting for the agent), `Succeeded`, `Failed`, or `Skipped`

2. **Check the agent.** In **Pools and agents**, or with the API, check its `status`, `enabled` and `lastHeartbeatAt`:

   ```bash
   curl -sS "https://ci.example.internal/api/agents?pool=windows-iis-prod&status=offline" \
     -H "Authorization: Bearer $MZ_API_TOKEN"
   ```

   On the host (a self-contained install names its service `minzo.<pool>.<name>`, and a branded agent uses its product name in place of `minzo`):

   Linux:

   ```bash
   sudo systemctl status minzo
   sudo journalctl -u minzo --since "1 hour ago"
   curl -sSI https://ci.example.internal/ | head -n 1
   ```

   Windows:

   ```powershell
   Get-Service minzo
   Get-WinEvent -FilterHashtable @{LogName='Application'; ProviderName='minzo'} -MaxEvents 50
   Get-WinEvent -LogName System -MaxEvents 50 | Where-Object Message -match 'minzo-client|restart|shutdown'
   Test-NetConnection ci.example.internal -Port 443     # or the port of MZ_PUBLIC_URL
   ```

   A service that stopped with exit code 3 had its credential refused: the agent was deleted or re-registered elsewhere. It does not restart on its own. When the service or the host is restarted anyway, the agent keeps running but logs `agent token request answered 401 Unauthorized`. In both cases run `configure` again ([rotate-registration-token-and-agent-secret.md](rotate-registration-token-and-agent-secret.md)).

3. **Act on the case that matches.**

   **A. The agent is back before the hook's `wait_until`.** `on.failure` runs on its own. Wait for it to finish, then go to step 4.

   **B. The agent is back after `wait_until`, or the job has no `on.failure`.** No rollback ran, so the target is in an unknown state. Run the rollback on the host yourself, with the same script the pipeline uses:

   ```powershell
   & "<work>\<pipelineId>\templates\scripts\windows\iis-standard-rollback.ps1" `
       -AppName MyProdDotNetApp -BackupRoot 'D:\ci-backups'
   ```

   If the template checkout is gone from the workspace, take the script from the template repository at the run's pinned SHA (shown in the run's resources).

   **C. The host is gone or cannot be recovered.** Take it out of the target set so the environment can deploy again:

   ```bash
   # find the environment id, then the resource id
   curl -sS https://ci.example.internal/api/environments \
     -H "Authorization: Bearer $MZ_API_TOKEN"
   curl -sS https://ci.example.internal/api/environments/7/resources \
     -H "Authorization: Bearer $MZ_API_TOKEN"
   # remove it from the environment
   curl -sS -X DELETE https://ci.example.internal/api/environments/7/resources/34 \
     -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo"
   # disable the agent so it takes no work if it reappears
   curl -sS -X PATCH https://ci.example.internal/api/agents/60 \
     -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo" \
     -H "Content-Type: application/json" -d '{"enabled": false}'
   ```

   Removing the resource or disabling the agent both unblock deployments: a later deployment leaves a disabled target out with a warning ([../deployment-strategies.md](../deployment-strategies.md#removed-disabled-and-moved-targets)). If the host will never return, delete the agent instead (`DELETE /api/agents/60`): that also removes its resources and fails the queued dispatches pinned to it with `AgentLost`.

   When the agent is a target through its **pool** (a `pool` resource), it has no resource of its own. Do not remove the pool's resource, because that takes out every agent of the pool: only disable or delete the agent.

4. **Bring the fleet to one version.** Choose one:
   - **Fix forward:** once the cause is fixed, rerun the failed stage from the run page (`Rerun failed jobs` or `Rerun all jobs`, which needs `runs.rerun`), or queue a new run. A rerun of a deployment stage asks its environment's approval and lock checks again ([../environments-and-approvals.md](../environments-and-approvals.md#reruns)).
   - **Roll back the fleet:** rerun the deploy stage of the last good run with [redeploy-previous-build.md](redeploy-previous-build.md).

5. **Find the cause.** Common causes:
   - the host rebooted during the deployment (for example the deploy script or an OS update rebooted it)
   - a network or proxy outage between the host and the server
   - the agent process crashed, or the host ran out of memory or disk

   Record the cause in the incident.

## Verify

- The agent is online, with status `idle` or `busy`, and its `lastHeartbeatAt` is less than 10 s old (or the resource was removed on purpose, case C).
- The target serves the expected version (health check URL).
- The fix-forward run or the rerun deploy stage is `Succeeded` on every target, with no `target offline` error.
- The audit log shows any resource or agent changes you made (`environment.resource.remove`, `agent.update`).

## Rollback

- **You removed a resource (case C) and the host comes back healthy.** Re-run `minzo-client configure` on it with the same `--name`, `--environment` and `--tags`; a machine's own resource is created at registration. An agent that is a target through its pool needs only `--tags`. Re-registration never enables an agent you disabled, so then enable it (`PATCH /api/agents/{id}` with `{"enabled": true}`). See [rotate-registration-token-and-agent-secret.md](rotate-registration-token-and-agent-secret.md) for the configure command.
- **The manual rollback script failed.** Restore the site from the newest backup zip under the backup root by hand, then escalate.

## Escalation

| Situation | Escalate to |
|---|---|
| The same host loses its agent repeatedly | Host owner or infrastructure team |
| Many agents go `AgentLost` at the same time | Platform admin: likely a server, database, network or watchdog problem, not the targets. The watchdog waits one heartbeat timeout after its own outages, but a network partition between the agents and every server replica still marks them all offline (TD-40) |
| Target state unknown and users affected | Incident commander. Take the target out of the load balancer first |
| Contacts | TBD |
