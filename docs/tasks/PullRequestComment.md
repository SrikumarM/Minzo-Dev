# PullRequestComment@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog, with no date set.

> Works against the git host behind a `git` connection: GitHub, GitLab, or another host
> through its adapter. The adapter turns each call into the host's own API.

## Purpose

Writes a comment on a pull request or an issue on the git host, for example a test summary or
a link to a preview environment.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | A `git` connection that may write comments, for example one with an OAuth or personal access token. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `gitConnection` | — | connection:git | — | A `git` connection | Yes | Connection to the git host. |
| `repositoryName` | — | string | `$(Build.Repository.Name)` | `<owner>/<repo>` path on the host | Yes | Repository of the pull request or issue. |
| `id` | — | string | — | A pull request or issue number | No | Where to write the comment. Empty in a pull-request run means that run's pull request. |
| `comment` | — | multiLine | — | Markdown, if the host renders it | No | Text of the comment. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The target is `id` when set. Otherwise, in a pull-request run, it is
   `$(System.PullRequest.PullRequestId)`. Outside a pull-request run, an empty `id` fails the
   task.
3. The adapter of `gitConnection` posts `comment` to that pull request or issue.
4. The task fails when the repository or target does not exist, or the connection may not
   write comments. Behaviour when `comment` is empty: TBD.

## Examples

Post a summary on the pull request that triggered the run:

```yaml
steps:
  - task: PullRequestComment@1
    condition: eq(variables['Build.Reason'], 'PullRequest')
    inputs:
      gitConnection: git-host
      comment: |
        Build $(Build.BuildNumber) passed.
        Preview: https://preview.internal/pr-$(System.PullRequest.PullRequestId)/
```

## Migrating

See [task-map](../migration/task-map.md).
