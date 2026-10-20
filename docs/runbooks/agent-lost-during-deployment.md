# Runbook: agent lost during a deployment

> Status: design specification (Phase A). Not implemented yet.

Use this runbook when a target's agent stopped sending heartbeats during a deployment, or when a deployment refuses to start because a target is offline. It covers how to find the state of each target, how to finish the rollback, and how to get the environment deployable again.

Background: [../deployment-strategies.md](../deployment-strategies.md#7-agent-lost-during-a-deployment), [../agents.md](../agents.md#heartbeat-long-poll-and-the-watchdog).

## When to use

- A deployment run failed and a target dispatch shows the issue `AgentLost`.
- A deployment job failed before batch 1 with `target offline: <name>`.

How the platform reacts to a lost agent:

- No heartbeat for 45 s: the agent becomes `offline`, and its running dispatch fails with `AgentLost`.
- The halt rule applies: later batches are skipped.
- `on.failure` is queued for the lost target. It runs if the agent returns before the dispatch's `timeout_at`; otherwise it is `Skipped` with an issue.
- Until the agent is back, every deployment that selects this target fails before batch 1.

## Prerequisites and access

- Read access to the run (any role).
- To change environment resources or agents: Admin (`environments.manage`, `agents.manage`).
- Console or remote access to the target host through your normal operations path.
- The rollback script used by the pipeline, for example `scripts/windows/iis-standard-rollback.ps1` in the template repository, at the run's pinned template SHA.

## Steps

1. **Read the dispatch grid.** Open the run, then the deployment stage, then the dispatch grid. Note:
   - the lost target (resource and agent name) and its batch number
   - targets that `Succeeded`: they run the **new** version
   - targets that were `Skipped`: they run the **old** version
   - the state of the lost target's `on.failure` dispatch: `queued` (waiting for the agent), `Succeeded`, `Failed`, or `Skipped`

2. **Check the agent.** In **Pools & agents**, check its status and last heartbeat. On the host:

   Linux:

   ```bash
   sudo systemctl status ci-agent
   sudo journalctl -u ci-agent --since "1 hour ago"
   curl -sSI https://ci.example.internal/ | head -n 1
   ```

   Windows:

   ```powershell
   Get-Service ci-agent
   Get-WinEvent -LogName System -MaxEvents 50 | Where-Object Message -match 'ci-agent|restart|shutdown'
   Test-NetConnection ci.example.internal -Port 443     # or the port of CI_PUBLIC_URL
   ```

3. **Act on the case that matches.**

   **A. The agent is back before `timeout_at`.** `on.failure` runs on its own. Wait for it to finish, then go to step 4.

   **B. The agent is back after `timeout_at`.** `on.failure` was skipped, so the target is in an unknown state. Run the rollback on the host yourself, with the same script the pipeline uses:

   ```powershell
   & "<work>\<pipelineId>\templates\scripts\windows\iis-standard-rollback.ps1" `
       -AppName MyProdDotNetApp -BackupRoot 'D:\ci-backups'
   ```

   If the template checkout is gone from the workspace, take the script from the template repository at the run's pinned SHA (shown in the run's resources).

   **C. The host is gone or cannot be recovered.** Take it out of the target set so the environment can deploy again:

   ```bash
   # find the resource id
   curl -sS https://ci.example.internal/api/environments/7/resources \
     -H "Authorization: Bearer $CI_API_TOKEN"
   # remove it from the environment
   curl -sS -X DELETE https://ci.example.internal/api/environments/7/resources/34 \
     -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci"
   # disable the agent so it takes no work if it reappears
   curl -sS -X PATCH https://ci.example.internal/api/agents/60 \
     -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci" \
     -H "Content-Type: application/json" -d '{"enabled": false}'
   ```

   Removing the resource is the reliable way to unblock deployments. How a merely disabled target is treated is still open (see [../deployment-strategies.md](../deployment-strategies.md#12-open-items)).

4. **Bring the fleet to one version.** Choose one:
   - **Fix forward:** once the cause is fixed, queue a new run. Re-running only the failed stage is not available yet.
   - **Roll back the fleet:** redeploy the last good build with [redeploy-previous-build.md](redeploy-previous-build.md).

5. **Find the cause.** Common causes:
   - the host rebooted during the deployment (for example the deploy script or an OS update rebooted it)
   - a network or proxy outage between the host and the server
   - the agent process crashed, or the host ran out of memory or disk

   Record the cause in the incident.

## Verify

- The agent is `online` and its last heartbeat is less than 10 s old (or the resource was removed on purpose, case C).
- The target serves the expected version (health check URL).
- The fix-forward run or the redeploy is `Succeeded` on every target, with no `target offline` error.
- The audit log shows any resource or agent changes you made (`environment.resource.remove`, `agent.update`).

## Rollback

- **You removed a resource (case C) and the host comes back healthy.** Re-run `ci-agent configure` on it with `--environment` and `--tags`; resources are created at registration. Then enable the agent (`PATCH /api/agents/{id}` with `{"enabled": true}`). See [rotate-registration-token-and-agent-secret.md](rotate-registration-token-and-agent-secret.md) for the configure command.
- **The manual rollback script failed.** Restore the site from the newest backup zip under the backup root by hand, then escalate.

## Escalation

| Situation | Escalate to |
|---|---|
| The same host loses its agent repeatedly | Host owner or infrastructure team |
| Many agents go `AgentLost` at the same time | Platform admin: likely a server, database, network or watchdog problem, not the targets. After a server outage this is a known gap (TD-01 in [../tech-debt.md](../tech-debt.md)) |
| Target state unknown and users affected | Incident commander. Take the target out of the load balancer first |
| Contacts | TBD |
