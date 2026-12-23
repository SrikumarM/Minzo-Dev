# Runbook: rotate a registration token and an agent key

> Status: the routes and commands below are implemented in milestone M5; a token's rotate and edit in M14b and M1 (ADR 0056). The **Tokens** and **Pools and agents** screens do the same as the API calls shown.

Use this runbook to replace the registration token that new agents use, to rotate the token an autoscaler holds, to replace the key of an existing agent, or to contain a leaked credential. Each procedure keeps the fleet deploying while you rotate.

Background: [../agents.md](../agents.md#registration-tokens), [../agents.md](../agents.md#tokens-for-an-autoscaler), [../agents.md](../agents.md#re-registration-and-secret-rotation), [../security.md](../security.md#token-types-and-lifetimes).

## When to use

- Scheduled rotation.
- A fleet token is about to expire and autoscaling still needs it.
  If the token is clean and only its date is the problem, **extend** it instead: `POST /api/regtokens/{id}/renew` with `{"days": 30}`, or **Extend expiry** in the token's overflow menu on the Tokens screen. The value stays the same, so no host needs a new one. Renewing sets the expiry to now plus the days, works on an expired token that was not revoked, and keeps the use count. It needs `regtokens.renew`.
- A registration token appeared somewhere it should not (a log, a chat, a ticket).
- An agent host may be compromised, or staff with host access leave.

The two credentials are independent:

| Credential | Used | Rotating it affects |
|---|---|---|
| Registration token (`mz_…`) | Only by `minzo-client configure` | New registrations and re-registrations only. Running agents are not affected |
| An autoscaler's registration token, the same kind of value, held in its secret store | Only by `minzo-client configure`, from the autoscaler's secret store | VMs that boot after the rotation. Running agents are not affected |
| Agent private key (`agent.key`) | Signs assertions used to obtain one-hour `mza_…` access tokens | That one agent. It must re-run `configure` |

## Prerequisites and access

- Admin, or a global role with `regtokens.view`, `regtokens.create`, `regtokens.revoke`, `regtokens.renew`, `regtokens.rotate`, `agents.view`, `agents.edit` and `agents.delete`. At Own scope you can act only on the tokens you created and the agents they registered.
- Write access to wherever the token is stored: cloud-init templates, Windows user-data, launch templates, the secret store.
- Root or Administrator on the agent host, to replace its key.
- An API token in `MZ_API_TOKEN`. Creating, extending and revoking a registration token accepts an API token.
- A signed-in browser session to edit or rotate a token: both refuse API tokens, because an edit widens what an existing value reaches and a rotate mints a new one. Use the **Tokens** screen.

## Steps

### A. Rotate a registration token

1. **Create the new token** with the same scope, a short expiry (at most 365 days) and a tight `maxUses`:

   ```bash
   curl -sS https://ci.example.internal/api/regtokens \
     -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo" \
     -H "Content-Type: application/json" \
     -d '{"name": "linux-docker-prod-2026-11", "allowedPools": ["linux-docker-prod"],
          "allowedEnvironments": ["platform/production"], "autoCreate": false,
          "startDisabled": false, "expiresAt": "2026-11-20T00:00:00Z", "maxUses": 30}'
   ```

   The response shows the token once, in `token`. Put it straight into the secret store. Note its `id`.

2. **Update every place that uses the token:**
   - `MINZO_TOKEN` in `deploy/client/cloud-init.yaml`-based templates
   - `$token` in `deploy/client/user-data.ps1`-based templates
   - launch templates and autoscaling configuration

3. **Test.** Boot one new VM, or run `configure` on a test host. It must appear `idle` in the right pool, and in the right environment with the right tags:

   ```bash
   curl -sS "https://ci.example.internal/api/agents?pool=linux-docker-prod" \
     -H "Authorization: Bearer $MZ_API_TOKEN"
   ```

4. **Revoke the old token.** Find its id with `GET /api/regtokens`, then:

   ```bash
   curl -sS -X POST https://ci.example.internal/api/regtokens/3/revoke \
     -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo"
   ```

   The answer is `204`, also when it was revoked before. Running agents keep working.

5. **Clean up.** Search scripts and repositories for the old value, or for `mz_`, and remove it.

### B. Replace the key of one agent

1. **Wait until the agent is idle.** Check that `currentDispatchId` is `null` in `GET /api/agents`. A dispatch it is running when you re-register fails with `AgentLost`. For a deployment target, do not rotate during a deployment window.

2. **Have a valid registration token** whose scope includes this agent's pool and environments. Each `configure` spends one of its `maxUses`. If the token has `startDisabled`, the agent ends disabled and you must enable it in step 5.

3. **Re-run configure with the same name, pool, environment and tags.** The server replaces the public key and keeps the agent id. Pass `--environment` and `--tags` again: the agent's environment memberships become exactly the ones you pass.

   The commands use the default install. A self-contained install, the kind the install scripts make, has its service named `minzo.<pool>.<name>` and its program is run from its own folder, as `./minzo-client` (before agent 1.0.7 also with `MZ_AGENT_CONFIG_DIR` set to that folder), and a branded agent uses its product name in place of `minzo` ([../agents.md](../agents.md#self-contained-install-several-agents-on-one-host)).

   Linux:

   ```bash
   sudo systemctl stop minzo
   # --token-file keeps the new value out of argv and the sudo log (a sudo MINZO_TOKEN=... prefix
   # would be logged); the file is root-only and shredded right after.
   ( umask 077; printf '%s' 'mz_NEW' | sudo tee /root/.mztok >/dev/null )
   sudo minzo-client configure --url https://ci.example.internal --token-file /root/.mztok \
     --pool linux-docker-prod --name orders-03 \
     --environment production --tags docker,orders --work /var/lib/minzo
   sudo shred -u /root/.mztok
   sudo systemctl start minzo
   ```

   Windows:

   ```powershell
   Stop-Service minzo
   $env:MINZO_TOKEN = 'mz_NEW'
   & 'C:\Program Files\Minzo\minzo-client.exe' configure --url https://ci.example.internal `
       --pool windows-iis-prod --name web-01 --environment production --tags 'iis,web' --work 'D:\ci\_work'
   Remove-Item Env:MINZO_TOKEN
   Start-Service minzo
   ```

   Use the same `--name` as before (letter case does not matter). A different name registers a new agent instead of rotating this one.

4. `agent.key` now holds the new private key. Assertions signed by the old key stop working at once. The agent shows `offline` until the restarted service obtains access and sends its first heartbeat.

5. **Enable the agent if it is disabled.** Re-registration never enables an agent. If you disabled it first (procedure C), or the token has `startDisabled`, it stays disabled until you enable it:

   ```bash
   curl -sS -X PATCH https://ci.example.internal/api/agents/57 \
     -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo" \
     -H "Content-Type: application/json" -d '{"enabled": true}'
   ```

### C. Contain a leaked credential

1. **Agent key or host compromised:** disable the agent at once. Its heartbeat then answers `drain: true` and it gets no more work:

   ```bash
   curl -sS -X PATCH https://ci.example.internal/api/agents/57 \
     -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo" \
     -H "Content-Type: application/json" -d '{"enabled": false}'
   ```

   Then replace the key (procedure B). The agent stays disabled after the replacement until an admin enables it (procedure B, step 5).

   If the host itself is compromised, delete the agent instead. Its key and access stop working at once, its environment resources go with it, and the dispatch it was running and the queued dispatches pinned to it fail with `AgentLost`:

   ```bash
   curl -sS -X DELETE https://ci.example.internal/api/agents/57 \
     -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo"
   ```

2. **Registration token leaked:** revoke it (procedure A, step 4), then create a new one. Anyone who held it could have registered new agents, or re-registered an existing agent name in its pools.
   **An autoscaler's token leaked:** rotate it at once (procedure D), or revoke it if the autoscaling group is gone. Anyone who held it could have registered new agents into its pools; a token marked "only its own agents" can re-register only agents it registered itself. List them with `GET /api/agents?registeredBy={id}` and delete any you do not recognise.
3. **Rebuild** a compromised host from a clean image and register it with a new token.
4. **Review the audit log** for `agent.register`, `agent.reregister`, `regtoken.create`, `regtoken.edit`, `regtoken.rotate`, `regtoken.revoke`, `regtoken.renew` and `agent.update`, and review which dispatches the agent ran. The registration rows carry `registrationTokenId` and `clientAddress`, so you can list every agent a leaked token registered. Rows written before the token merge carry `robot.*` actions and `robotId` instead; the audit log is a hash chain, so they were never rewritten. The server log also warns `agent registration refused`, with name, pool and client address, for each refused attempt:

   ```bash
   curl -sS "https://ci.example.internal/api/audit?action=agent.reregister" \
     -H "Authorization: Bearer $MZ_API_TOKEN"
   ```

### D. Rotate the token an autoscaler holds

Rotation issues a new value for the same token, refuses the old one at once, and resets the expiry to 365 days; there is no overlap window. Agents that token registered keep their own keys and keep running jobs. Only VMs that boot between the rotation and the secret-store update fail to register, so plan a short pause in scale-out, or accept that those VMs retry.

If the value is clean and only its date is near, use **Extend expiry** instead: that changes nothing the autoscaler holds, so there is no window at all.

1. **Rotate.** On the **Tokens** screen choose the token, then **Rotate value**. The new value is shown once. The call behind it is `POST /api/regtokens/{id}/rotate` from a signed-in session.
2. **Store the new value** in the autoscaler's secret store at once, replacing the old one. Never put it in a VM image.
3. **Test.** Scale out by one VM. It must register: the token's `uses` and `lastUsedAt` grow, and the agent appears in the token's agent list:

   ```bash
   curl -sS "https://ci.example.internal/api/agents?registeredBy=7" \
     -H "Authorization: Bearer $MZ_API_TOKEN"
   ```

4. A VM that still holds the old value fails `configure` with `401 unauthorized`. Recycle it after the secret store holds the new value.

To retire the token, revoke it (**Revoke token** on the **Tokens** screen, or `POST /api/regtokens/{id}/revoke`). Revoking is permanent: a revoked token cannot be edited, extended or rotated back to life (`409`); create a new token instead.

## Verify

- **Token:** a new VM registers with the new token and the token's `uses` goes up. `configure` with the old token fails with `401 unauthorized`.
- **Rotated token:** a new VM registers with the new value, the token's `uses` and `lastUsedAt` go up and its `rotatedAt` shows the rotation. `configure` with the old value fails with `401 unauthorized`. Agents registered before the rotation still run jobs.
- **Agent key:** the agent is `idle` with the **same agent id**. Its `lastHeartbeatAt` is less than 10 s old. Its environment resource keeps its tags. The audit log has an `agent.reregister` entry.
- The next job, or a test job, runs on the agent.

## Rollback

- **Token:** both tokens work until you revoke the old one. Revoke only after the test in A3 passes. If the new token has the wrong scope, **Edit token** corrects its pools and environments without changing its value.
- **Rotated token:** there is no way back to the old value. If the new value was lost before it reached the secret store, rotate again.
- **Agent key:** there is no way back to the old key; this is by design. If `configure` failed after the server replaced the key, `minzo-client run` cannot sign in: it logs one warning with `agent token request answered 401 Unauthorized` and keeps trying. Run `configure` again with a valid token.
- **Duplicate agent** (you used a different `--name` by mistake): delete the extra agent with `DELETE /api/agents/{id}`.
- **Agent left its environment** (you left out `--environment`): run `configure` again with the right `--environment` and `--tags`.

## Escalation

| Situation | Escalate to |
|---|---|
| `configure` returns `401` or `403` | Admin: check the token's `expiresAt`, `uses`, `revokedAt` and scope |
| `configure` returns `404` or `409` | Admin: create the missing pool or environment, or remove the resource of another agent that has this name |
| Suspected compromise | Security team |
| Contacts | TBD |
