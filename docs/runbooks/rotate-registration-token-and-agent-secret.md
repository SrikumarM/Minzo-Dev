# Runbook: rotate a registration token and an agent secret

> Status: design specification (Phase A). Not implemented yet.

Use this runbook to replace the registration token that new agents use, to rotate the secret of an existing agent, or to contain a leaked credential. Each procedure keeps the fleet deploying while you rotate.

Background: [../agents.md](../agents.md#registration-tokens), [../security.md](../security.md#token-types-and-lifetimes).

## When to use

- Scheduled rotation.
- A fleet token is about to expire and autoscaling still needs it.
- A registration token appeared somewhere it should not (a log, a chat, a ticket).
- An agent host may be compromised, or staff with host access leave.

The two credentials are independent:

| Credential | Used | Rotating it affects |
|---|---|---|
| Registration token (`rt_…`) | Only by `ci-agent configure` | New registrations only. Running agents are not affected |
| Agent secret | Every agent API call | That one agent. It must re-run `configure` |

## Prerequisites and access

- Admin: `regtokens.manage` and `agents.manage`.
- Write access to wherever the token is stored: cloud-init templates, Windows user-data, launch templates, the secret store.
- Root or Administrator on the agent host, for secret rotation.
- An API token in `CI_API_TOKEN`.

## Steps

### A. Rotate a registration token

1. **Create the new token** with the same scope, a short expiry and a tight `max_uses`:

   ```bash
   curl -sS https://ci.example.internal/api/regtokens \
     -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci" \
     -H "Content-Type: application/json" \
     -d '{"name": "linux-docker-prod-2026-11", "allowedPools": ["linux-docker-prod"],
          "allowedEnvironments": ["production"], "autoCreate": false,
          "expiresAt": "2026-11-20T00:00:00Z", "maxUses": 30}'
   ```

   The response shows the token once. Put it straight into the secret store.

2. **Update every place that uses the token:**
   - `CI_REG_TOKEN` in `deploy/cloud-init.yaml`-based templates
   - `--token` in `deploy/user-data.ps1`-based templates
   - launch templates and autoscaling configuration

3. **Test.** Boot one new VM, or run `configure` on a test host. It must appear `online` in the right pool, and in the right environment with the right tags.

4. **Revoke the old token.** In the UI, open **Registration tokens** and click **Revoke**. (The API endpoint is still TBD; the data model has a `revoked` flag.) Running agents keep working.

5. **Clean up.** Search scripts and repositories for the old value, or for `rt_`, and remove it.

### B. Rotate the secret of one agent

1. **Wait until the agent is idle.** In **Pools & agents**, check that it has no current dispatch. For a deployment target, do not rotate during a deployment window.

2. **Have a valid registration token** whose scope includes this agent's pool and environments. Each `configure` uses one of its `max_uses`.

3. **Re-run configure with the same name, pool, environment and tags.** The server rotates the secret and keeps the agent id.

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
   & C:\ci-agent\ci-agent.exe configure --url https://ci.example.internal --token 'rt_NEW' `
       --pool windows-iis-prod --name web-01 --environment production --tags iis,web --work D:\ci\_work
   Start-Service ci-agent
   ```

   Use the same `--name` as before. A different name registers a new agent instead of rotating this one.

4. `credentials.json` now holds the new secret. The old secret stops working at once.

### C. Contain a leaked credential

1. **Agent secret or host compromised:** disable the agent at once, so it takes no more work:

   ```bash
   curl -sS -X PATCH https://ci.example.internal/api/agents/57 \
     -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci" \
     -H "Content-Type: application/json" -d '{"enabled": false}'
   ```

   If the host itself is compromised, delete the agent. Its secret and its environment resources go with it:

   ```bash
   curl -sS -X DELETE https://ci.example.internal/api/agents/57 \
     -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci"
   ```

2. **Registration token leaked:** revoke it (procedure A, step 4), then create a new one.
3. **Rebuild** a compromised host from a clean image and register it with a new token.
4. **Review the audit log** for `agent.register`, `agent.reregister`, `regtoken.create` and `agent.update`, and review which dispatches the agent ran.

## Verify

- **Token:** a new VM registers with the new token and the token's `uses` goes up. `configure` with the old token fails with `401 unauthorized`.
- **Secret:** the agent is `online` with the **same agent id**. Its last heartbeat is less than 10 s old. Its environment resource keeps its tags. The audit log has an `agent.reregister` entry.
- The next job, or a test job, runs on the agent.

## Rollback

- **Token:** both tokens work until you revoke the old one. Revoke only after the test in A3 passes. If the new token has the wrong scope, create another one.
- **Secret:** there is no way back to the old secret; this is by design. If `configure` failed after the server rotated the secret, the agent logs `401` errors. Run `configure` again with a valid token.
- **Duplicate agent** (you used a different `--name` by mistake): delete the extra agent with `DELETE /api/agents/{id}`.

## Escalation

| Situation | Escalate to |
|---|---|
| `configure` returns `401` or `403` | Admin: check the token's expiry, `uses` and scope |
| Re-registration refused because the token "does not allow" keeping the agent id | Platform admin. The exact rule is still open (see [../agents.md](../agents.md#open-items)) |
| Suspected compromise | Security team |
| Contacts | TBD |
