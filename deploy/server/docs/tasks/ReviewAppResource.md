# ReviewAppResource@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.
>
> Tier: Svc. Needs a platform service that does not exist yet; backlog.
>
> Needs a **review-environment provider**: a server service that clones an environment resource
> into a short-lived review resource, for example one per pull request. Environments hold only
> VM and pool resources today; backlog.

## Purpose

Creates a review resource in an environment, cloned from an existing resource of that
environment, so that a deployment job can deploy a pull request to its own target. Reviewers can
then try the change before it is merged.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Pool | Agent pools, in a deployment job. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means no alias. `—` in the Default column means no default. `—` in
the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `resourceName` | — | string | — | A resource of the environment | Yes | Existing resource that serves as the template. Its kind decides the kind of the new resource. |
| `baseEnvironmentName` | — | string | — | An environment name | No | Environment that holds `resourceName`. When it is empty: the deployment job's environment (TBD). |
| `reviewResourceName` | — | string | — | — | No | Name of the new review resource. Name used when it is empty: TBD. |

## Outputs

None.

## Behaviour

1. Until a review-environment provider exists, the compiler rejects the task with an error that
   names the missing service.
2. Once it exists:
   - The task runs in a step of a deployment job, normally in `preDeploy`.
   - The provider clones `resourceName` of `baseEnvironmentName` into `reviewResourceName`, and
     adds the new resource to the environment.
   - Later steps of the job deploy to the new resource.
   - When the review resource is removed (for example when the pull request closes): TBD.

## Examples

Create a review resource for each pull request:

```yaml
jobs:
  - deployment: Review
    environment: orders-dev
    strategy:
      runOnce:
        preDeploy:
          steps:
            - task: ReviewAppResource@1
              inputs:
                resourceName: main-namespace
                reviewResourceName: pr-$(System.PullRequest.PullRequestId)
        deploy:
          steps:
            - script: ./deploy.sh
```

## Migrating

See [task-map](../migration/task-map.md).
