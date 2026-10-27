# RunMetadataPublish@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.
>
> Tier: Svc. Needs a platform service that does not exist yet; backlog.
>
> Needs the **run-metadata store**: a server service that keeps signed facts about each run
> (commit, artifacts, images, test results) for later checks. It does not exist yet; backlog.

## Purpose

Records the metadata of the current run in the run-metadata store, so that a later check can
judge an artifact by the evidence of the run that built it. It is meant to be added to jobs by
the server, not written by hand in pipeline YAML.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The task would be built into the agent. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

None. The source task has no inputs.

## Outputs

None.

## Behaviour

1. Until the run-metadata store exists, the compiler rejects the task with an error that names
   the missing service.
2. Once the store exists:
   - The server would insert the task into jobs when a project setting turns run metadata on.
     The setting's name: TBD.
   - The agent collects the run's metadata and sends it to the store. Which facts it collects,
     and how they are signed: TBD.
   - A check would read the store before a deployment. Which check kind: TBD. See
     [../environments-and-approvals.md](../environments-and-approvals.md).

## Examples

Written by hand, which is not the intended use:

```yaml
steps:
  - task: RunMetadataPublish@1
    displayName: Record run metadata
```

## Migrating

See [task-map](../migration/task-map.md).
