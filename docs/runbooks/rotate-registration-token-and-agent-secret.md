# Runbook: rotate a registration token and an agent secret

> Status: the routes and commands below are implemented in milestone M5. The **Registration tokens** and **Pools & agents** screens arrive with the web UI (M14); until then use the API calls shown.

Use this runbook to replace the registration token that new agents use, to rotate the secret of an existing agent, or to contain a leaked credential. Each procedure keeps the fleet deploying while you rotate.

Background: [../agents.md](../agents.md#registration-tokens), [../agents.md](../agents.md#re-registration-and-secret-rotation), [../security.md](../security.md#token-types-and-lifetimes).

## When to use

- Scheduled rotation.
- A fleet token is about to expire and autoscaling still needs it.
- A registration token appeared somewhere it should not (a log, a chat, a ticket).
- An agent host may be compromised, or staff with host access leave.

The two credentials are independent:

| Credential | Used | Rotating it affects |
|---|---|---|
| Registration token (`rt_…`) | Only by `ci-agent configure` | New registrations and re-registrations only. Running agents are not affected |
| Agent secret (`cas_…`) | Every agent API call | That one agent. It must re-run `configure` |

## Prerequisites and access

- Admin: `regtokens.manage` and `agents.manage`, in a global role.
- Write access to wherever the token is stored: cloud-init templates, Windows user-data, launch templates, the secret store.
- Root or Administrator on the agent host, for secret rotation.
- An API token in `CI_API_TOKEN`. Creating registration tokens accepts an API token.

## Steps

### A. Rotate a registration token

1. **Create the new token** with the same scope, a short expiry (at most 365 days) and a tight `maxUses`:

   ```bash
   curl -sS https://ci.example.internal/api/regtokens \
     -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci" \
     -H "Content-Type: application/json" \
     -d '{"name": "linux-docker-prod-2026-11", "allowedPools": ["linux-docker-prod"],
          "allowedEnvironments": ["platform/production"], "autoCreate": false,
          "startDisabled": false, "expiresAt": "2026-11-20T00:00:00Z", "maxUses": 30}'
   ```

   The response shows the token once, in `token`. Put it straight into the secret store. Note its `id`.

2. **Update every place that uses the token:**
   - `CI_REG_TOKEN` in `deploy/cloud-init.yaml`-based templates
   - `$token` in `deploy/user-data.ps1`-based templates
   - launch templates and autoscaling configuration

3. **Test.** Boot one new VM, or run `configure` on a test host. It must appear `idle` in the right pool, and in the right environment with the right tags:

   ```bash
   curl -sS "https://ci.example.internal/api/agents?pool=linux-docker-prod" \
     -H "Authorization: Bearer $CI_API_TOKEN"
   ```

4. **Revoke the old token.** Find its id with `GET /api/regtokens`, then:

   ```bash
   curl -sS -X POST https://ci.example.internal/api/regtokens/3/revoke \
     -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci"
   ```

   The answer is `204`, also when it was revoked before. Running agents keep working.

5. **Clean up.** Search scripts and repositories for the old value, or for `rt_`, and remove it.

### B. Rotate the secret of one agent

1. **Wait until the agent is idle.** Check that `currentDispatchId` is `null` in `GET /api/agents`. A dispatch it is running when you re-register fails with `AgentLost`. For a deployment target, do not rotate during a deployment window.

2. **Have a valid registration token** whose scope includes this agent's pool and environments. Each `configure` spends one of its `maxUses`. If the token has `startDisabled`, the agent ends disabled and you must enable it in step 5.

3. **Re-run configure with the same name, pool, environment and tags.** The server rotates the secret and keeps the agent id. Pass `--environment` and `--tags` again: the agent's environment memberships become exactly the ones you pass.

   Linux:

   ```bash
   sudo systemctl stop ci-agent
   sudo ci-agent configure --url https://ci.example.internal --token rt_NEW \
     --pool linux-docker-prod --name orders-03 \
     --environment production --tags docker,orders --work /var/lib/ci-agent
   sudo systemctl start ci-agent
   ```

   Windows:

   ```powershell
   Stop-Service ci-agent
   & 'C:\Program Files\ci-agent\ci-agent.exe' configure --url https://ci.example.internal --token 'rt_NEW' `
       --pool windows-iis-prod --name web-01 --environment production --tags 'iis,web' --work 'D:\ci\_work'
   Start-Service ci-agent
   ```

   Use the same `--name` as before (letter case does not matter). A different name registers a new agent instead of rotating this one.

4. `credentials.json` now holds the new secret. The old secret stops working at once. The agent shows `offline` until the restarted service sends its first heartbeat.

5. **Enable the agent if it is disabled.** Re-registration never enables an agent. If you disabled it first (procedure C), or the token has `startDisabled`, it stays disabled until you enable it:

   ```bash
   curl -sS -X PATCH https://ci.example.internal/api/agents/57 \
     -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci" \
     -H "Content-Type: application/json" -d '{"enabled": true}'
   ```

### C. Contain a leaked credential

1. **Agent secret or host compromised:** disable the agent at once. Its heartbeat then answers `drain: true` and it gets no more work:

   ```bash
   curl -sS -X PATCH https://ci.example.internal/api/agents/57 \
     -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci" \
     -H "Content-Type: application/json" -d '{"enabled": false}'
   ```

   Then rotate the secret (procedure B). The agent stays disabled after the rotation until an admin enables it (procedure B, step 5).

   If the host itself is compromised, delete the agent instead. Its secret stops working at once, its environment resources go with it, and the dispatch it was running and the queued dispatches pinned to it fail with `AgentLost`:

   ```bash
   curl -sS -X DELETE https://ci.example.internal/api/agents/57 \
     -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci"
   ```

2. **Registration token leaked:** revoke it (procedure A, step 4), then create a new one. Anyone who held it could have registered new agents, or re-registered an existing agent name in its pools.
3. **Rebuild** a compromised host from a clean image and register it with a new token.
4. **Review the audit log** for `agent.register`, `agent.reregister`, `regtoken.create`, `regtoken.revoke` and `agent.update`, and review which dispatches the agent ran. The registration rows carry `registrationTokenId` and `clientAddress`, so you can list every agent a leaked token registered:

   ```bash
   curl -sS "https://ci.example.internal/api/audit?action=agent.reregister" \
     -H "Authorization: Bearer $CI_API_TOKEN"
   ```

## Verify

- **Token:** a new VM registers with the new token and the token's `uses` goes up. `configure` with the old token fails with `401 unauthorized`.
- **Secret:** the agent is `idle` with the **same agent id**. Its `lastHeartbeatAt` is less than 10 s old. Its environment resource keeps its tags. The audit log has an `agent.reregister` entry.
- The next job, or a test job, runs on the agent.

## Rollback

- **Token:** both tokens work until you revoke the old one. Revoke only after the test in A3 passes. If the new token has the wrong scope, create another one; tokens cannot be edited.
- **Secret:** there is no way back to the old secret; this is by design. If `configure` failed after the server rotated the secret, `ci-agent run` exits with code 3 and logs that the server refused its secret. Run `configure` again with a valid token.
- **Duplicate agent** (you used a different `--name` by mistake): delete the extra agent with `DELETE /api/agents/{id}`.
- **Agent left its environment** (you left out `--environment`): run `configure` again with the right `--environment` and `--tags`.

## Escalation

| Situation | Escalate to |
|---|---|
| `configure` returns `401` or `403` | Admin: check the token's `expiresAt`, `uses`, `revokedAt` and scope |
| `configure` returns `404` or `409` | Admin: create the missing pool or environment, or remove the resource of another agent that has this name |
| Suspected compromise | Security team |
| Contacts | TBD |
