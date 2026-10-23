# ChefDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. Use a `script` step that runs the Chef CLI instead.

## Purpose

Rolls a release out through a Chef environment by changing attributes on the environment. The
nodes in that environment apply the new values on their next chef-client run, and the task
waits for them to do so.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows agents |
| Requirements | `knife` (from Chef Workstation) on the agent. Capability name: TBD. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` means no alias, no default, or any value. Names match case-insensitively. Inputs marked *extension* are platform additions.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `connectedServiceName` | — | connection:generic | — | — | Yes | Connection to the Chef server: its URL, the client name and the client key. |
| `Environment` | — | string | — | — | Yes | Chef environment to edit. The nodes in it pick up the change on their next run. |
| `Attributes` | — | multiLine | — | — | Yes | JSON object. Each key is a dotted path to a leaf attribute, such as `default_attributes.appVersion`, and each value is its new value. A path that does not exist fails the task. |
| `chefWaitTime` | — | string | `30` | — | Yes | Minutes to wait for the environment's nodes to converge before the task gives up. |

## Outputs

None.

## Behaviour

1. Write a temporary knife configuration from `connectedServiceName`.
2. Download the environment named by `Environment`.
3. Parse `Attributes` as JSON. For each key, find the leaf attribute at that dotted path. A
   path that does not exist fails the task before anything is changed.
4. Set the new values and upload the environment.
5. Wait up to `chefWaitTime` minutes for the environment's nodes to finish a chef-client run
   with the new values. How the task detects that a node has converged: TBD.
6. The task fails when the time runs out, or when a node reports a failed run.
7. The temporary knife configuration is deleted in every case.

## Examples

Point production at the new build and wait up to 20 minutes:

```yaml
steps:
  - task: ChefDeploy@1
    inputs:
      connectedServiceName: chef-prod
      Environment: production
      Attributes: |
        { "default_attributes.orders.version": "$(Build.BuildNumber)",
          "override_attributes.orders.dropUrl": "https://files.example.internal/orders/$(Build.BuildNumber)" }
      chefWaitTime: '20'
```

## Migrating

See [task-map](../migration/task-map.md).
