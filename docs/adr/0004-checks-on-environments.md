# ADR 0004: Checks live on environments, never in YAML

> Status: implemented in milestone M10. [ADR 0018](0018-environment-checks-approvals-and-locks.md) records the mechanism: the stage gate, approval records and lock rows.

This record explains why approvals, branch control, required templates and locks are configured
on environments in the server, not in pipeline YAML. It is for anyone working on checks,
approvals or environment administration.

**Status:** Accepted (2026-10-20)

## Context

- Production releases need a gate: the stage waits in "Pending Approval" until a Release Manager
  or Admin clicks "Approve & Release".
- Developers hold `pipelines.manage` and can edit pipeline YAML. If the gate were declared in
  YAML, a one-line edit would remove it.
- One environment (for example `production`) is used by many pipelines. Its rules should be
  defined once.

## Decision

- Checks are rows in `environment_checks`, ordered by `ordinal`, managed through
  `POST /api/environments/{id}/checks`. Managing them needs `environments.manage` (Admin only).
- Four check kinds:

  | Kind | Effect |
  |---|---|
  | `branch_control` | `Build.SourceBranch` must match an allowed pattern, or the stage fails. |
  | `required_template` | The run's `templates_used` must include an allowed repository, path and ref, or the stage fails. |
  | `approval` | The stage waits (status `waiting`, `waitingReason: approval`) until enough approvers decide; reject fails, expiry skips. |
  | `exclusive_lock` | One run at a time per environment; `lockBehavior` decides whether later runs wait or older waiting runs are cancelled. |

- The scheduler evaluates the checks of every environment a stage uses before the stage starts.
- Details and payload examples: [environments-and-approvals.md](../environments-and-approvals.md).

## Alternatives considered

| Alternative | Why rejected |
|---|---|
| Approval steps in YAML (`ManualApproval@1` only) | Removable by a YAML edit. Kept for optional human pauses, not as the production gate. |
| Per-pipeline gate settings | Every pipeline must be configured correctly; Developers can edit pipeline settings. |
| Protect YAML through git branch rules alone | Depends on each git host's settings; does not cover template content or redeploys. |

## Consequences

**Positive**

- No YAML change can remove or weaken a production gate.
- `required_template` ensures production deploys go through the approved central template.
- Checks apply equally to fresh runs and redeploys ([ADR 0005](0005-redeploy-guard-plan-rewrite.md)).
- One configuration per environment, shared by all pipelines.

**Negative**

- Gates are not visible in code review; authors must look at the environment in the UI or API.
- Checks need their own UI, API, audit trail and tests.
- Changing checks is an Admin action; Release Managers cannot edit them.

## Revisit when

- Teams need delegated, per-project control of environment checks.
- New check kinds are requested (for example business-hours windows or external status queries).
