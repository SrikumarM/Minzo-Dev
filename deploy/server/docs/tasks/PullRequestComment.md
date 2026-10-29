# PullRequestComment@1

> Status: implemented after v1, in batch T3-4 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

> Works against the git host behind a `git` connection of kind `github` (GitHub and GitHub
> Enterprise Server), `gitlab` (gitlab.com or self-managed) or `ms-git-repos`. The agent calls
> the host's own API with the connection's token.

## Purpose

Writes a comment on a pull request or an issue on the git host, for example a test summary or
a link to a preview environment.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | A `git` connection that may write comments, for example one with an OAuth or personal access token. The connection must neither poll nor report status ([git-hosts.md](../git-hosts.md)); a run from a fork receives no connections, so the task fails there. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `gitConnection` | — | connection:git | — | A `git` connection | Yes | Connection to the git host. |
| `repositoryName` | — | string | `$(Build.Repository.Name)` | `<owner>/<repo>` path on the host; `<project>/<repo>` on `ms-git-repos` | Yes | Repository of the pull request or issue. |
| `id` | — | string | — | A pull request or issue number; a merge request `iid` on `gitlab` | No | Where to write the comment. Empty in a pull-request run means that run's pull request. |
| `comment` | — | multiLine | — | Markdown, if the host renders it | No | Text of the comment. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The target is `id` when set. Otherwise, in a pull-request run, it is
   `$(System.PullRequest.PullRequestId)`. Outside a pull-request run, an empty `id` fails the
   task.
3. The agent posts `comment` to that pull request or issue through the host's API:
   - `github`: `POST repos/<repo>/issues/<id>/comments`. GitHub numbers pull requests and
     issues together, so the same call comments on either.
   - `gitlab`: `POST projects/<repo>/merge_requests/<id>/notes`. `id` is a merge request
     `iid`, as `System.PullRequest.PullRequestId` is in a merge request run.
   - `ms-git-repos`: a new comment thread on the pull request,
     `POST <project>/_apis/git/repositories/<repo>/pullRequests/<id>/threads` (API version
     7.1) under the connection's organization URL. That host has no issues.
4. The task fails when the repository or target does not exist or the token cannot see it
   (the host answers 404), or the connection may not write comments (401 or 403). The message
   says which.
5. An empty `comment` posts nothing: the step succeeds with a warning.

Deviations from the reference task:

- On `gitlab`, `id` names a merge request only. GitLab numbers issues and merge requests
  separately, so a number cannot say which one it means; issue comments are not supported
  there.
- A `generic-git` connection has no host API, so `gitConnection` does not take one: the
  pipeline fails to compile.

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
