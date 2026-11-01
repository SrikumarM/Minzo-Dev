# ManualPause@1

> Status: implemented after v1, in Tier 3 batch T3-1 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).
> It runs on the approval records and routes of `ManualApproval@1`; the web UI shows it as a pause.

> Tier: T3. Implemented after the v1 core.

## Purpose

Pauses a server job so that someone can do a manual step, then resume or reject the run. It
differs from `ManualApproval@1` in that it has no approver list: anyone with the
`approvals.decide` permission may respond.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Runs in the server. No agent is used. |
| Pool | `pool: server` only. |
| Who may respond | Users who hold the `approvals.decide` permission in the run's project, the user who queued the run included. |

Like `ManualApproval@1`, this task is not a release gate: anyone who can edit the YAML can remove
it. Production gates belong on the environment as an approval check. See
[../environments-and-approvals.md](../environments-and-approvals.md).

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `instructions` | — | multiLine | — | — | No | Text shown to the person who resumes or rejects the run. Variables are expanded. |
| `emailRecipients` | — | string | — | — | No | Users or groups to tell that the run is paused, comma-separated or one per line. Shown on the pause as given, as the approval's `notifyUsers`; nothing is sent. |
| `onTimeout` | — | pickList | `reject` | `reject`, `resume` | No | Result when nobody responds before the timeout: `reject` fails the task, `resume` lets the job go on. |

## Outputs

None.

## Behaviour

1. The scheduler runs the task inline in the server when it reaches the `pool: server` job. It
   creates a pending approval of kind `manual`, as `ManualApproval@1` does, with `task:
   ManualPause` and no approvers. It names the job instead of an environment.
2. The job waits. The pause is listed by `GET /api/approvals` with its `instructions` and, as
   `notifyUsers`, its `emailRecipients`. The platform sends no email: the inbox is the web UI.
   The run page shows **Review**, whose panel shows the pause with **Reject** and **Resume**, and
   the Dashboard's "Waiting for your review" lists it for every user who may decide it. The
   recipients are not resolved to users and get no extra rights; they are not told (TD-245 in
   [../tech-debt.md](../tech-debt.md)); a project channel subscribed to `approval.waiting` is
   ([ADR 0036](../adr/0036-notifications.md)).
3. A user who holds `approvals.decide` in the run's project responds with
   `POST /api/approvals/{id}/approve` (resume) or `…/reject`. A user without it gets `403`
   (`no_permission`). One answer decides:
   - Resume: the task succeeds and the job goes on to its next step.
   - Reject: the task fails with `approval <id> was rejected by <user>: <comment>`, and the job
     fails. A reject needs a comment (`400` without one).
4. The step's `timeoutInMinutes`, capped by the job's deadline, limits the wait; the approval's
   `expiresAt` shows it. A server job's `timeoutInMinutes` is at most 43200, so the wait never
   exceeds 30 days, as for `ManualApproval@1`. When the time runs out, the approval becomes
   `expired`:
   - `onTimeout: reject`: the task fails with `approval <id> expired: nobody responded in time`.
   - `onTimeout: resume`: the task succeeds and the job goes on.
   When the wait ends at the job's deadline, `onTimeout` sets the step's result, and then the job
   times out as usual. Give the step a shorter `timeoutInMinutes` for `resume` to go on.
5. Canceling the run ends the wait, whatever the job's condition: the task ends `Canceled` and the
   approval `canceled`. Every response is written to the audit log as `approval.approve` or
   `approval.reject`, and every expiry as `approval.expire`.
6. The scheduler looks at the waiting step on its 2 s tick, so a response takes effect within
   about 2 s.

Deviations from the reference task: `emailRecipients` sends no email, and a resume is recorded as
an `approve` decision, the approvals API's one word for it.

## Examples

```yaml
jobs:
  - job: SwapDns
    pool: server
    timeoutInMinutes: 240
    steps:
      - task: ManualPause@1
        inputs:
          instructions: Switch the DNS record for $(Build.BuildNumber), then resume.
          emailRecipients: network-team
          onTimeout: reject
```

## Migrating

See [task-map](../migration/task-map.md).
