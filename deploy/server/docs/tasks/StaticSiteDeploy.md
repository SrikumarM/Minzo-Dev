# StaticSiteDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.

> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog.

## Purpose

Builds a static web front end, and optionally its serverless API, then uploads both to a cloud
static-site hosting service. It can deploy to production or to a named preview environment.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux. The build runs in the provider's builder container. |
| Automatic demands | None. A docker daemon on the agent: TBD, it depends on the adapter. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
Paths are relative to `workingDirectory` unless the description says otherwise.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `workingDirectory` | `cwd`, `rootDirectory` | filePath | `$(System.DefaultWorkingDirectory)` | An absolute path | No | Folder the task runs in. Empty means the default working folder. |
| `app_location` | — | string | — | — | No | Folder of the front-end source code. With `skip_app_build: true`, the folder of the already built site. |
| `app_build_command` | — | string | — | — | No | Custom command the builder runs to build the front end. |
| `output_location` | — | string | — | — | No | Folder of the built front end, relative to `app_location`. Use `''` when the build is skipped and the task only deploys. |
| `api_location` | — | string | — | — | No | Folder of the serverless API source code. |
| `api_build_command` | — | string | — | — | No | Custom command the builder runs to build the API. |
| `routes_location` | — | string | — | — | No | Folder of a `routes.json` file. That file format is deprecated; prefer `config_file_location`. |
| `config_file_location` | — | string | — | — | No | Folder of the `staticwebapp.config.json` file. |
| `skip_app_build` | — | boolean | — | `true`, `false` | No | Do not build the front end; deploy `app_location` as it is. |
| `skip_api_build` | — | boolean | — | `true`, `false` | No | Do not build the API. |
| `is_static_export` | — | boolean | — | `true`, `false` | No | Set when the framework exports plain static HTML, as `next export` does. |
| `verbose` | — | boolean | — | `true`, `false` | No | Log in detail. |
| `build_timeout_in_minutes` | — | int | — | A whole number of minutes | No | Time limit for the front-end build. |
| `cloud_static_web_apps_api_token` | — | string | — | — | No | Deployment token of the target site. Not needed when the token reaches the task as an environment variable. Pass it from a secret variable. |
| `deployment_environment` | — | string | — | — | No | Preview environment to deploy to. Empty means production. Takes precedence over `production_branch`. |
| `production_branch` | — | string | — | — | No | Branch that deploys to production. When it is set and `deployment_environment` is empty, other branches deploy to preview environments. |
| `data_api_location` | — | string | — | — | No | Folder of the data API configuration files. |
| `cloud_access_token` | — | string | — | — | No | Access token for the deployment, as an alternative to the deployment token. Not needed when it reaches the task as a variable. Pass it from a secret variable. |
| `default_hostname` | — | string | — | — | No | Default host name of the target site. Not needed when it reaches the task as an environment variable. |

`cloud_access_token` and `default_hostname` are in the latest source task definition but not on
its reference page.

## Outputs

| Output | Meaning |
|---|---|
| `STATICSITEDEPLOY_STATIC_WEB_APP_URL` | URL of the site after a successful deployment. |

## Behaviour

1. Ask the provider adapter for its builder image and upload endpoint. Without an adapter the
   task fails at compile time.
2. Unless `skip_app_build: true`, build the front end in `app_location` with the builder. Use
   `app_build_command` when it is set. Stop the build after `build_timeout_in_minutes`.
3. Unless `skip_api_build: true`, build the API in `api_location` the same way, with
   `api_build_command` when it is set.
4. Pick the target: `deployment_environment` when set. Otherwise production when the run's
   branch is `production_branch` or no production branch is set, and a preview environment
   when it is not.
5. Upload the built site and API with the deployment token, or with `cloud_access_token`. The
   tokens never appear in the log.
6. Set the `STATICSITEDEPLOY_STATIC_WEB_APP_URL` output to the deployed site's URL.
7. The task fails when a build fails or times out, or when the upload is rejected.

## Examples

```yaml
steps:
  - checkout: self
  - task: StaticSiteDeploy@1
    inputs:
      app_location: /web
      api_location: /api
      output_location: dist
      production_branch: main
      cloud_static_web_apps_api_token: $(siteDeployToken)
```

Deploy a site that an earlier step already built:

```yaml
steps:
  - script: npm ci && npm run build
    workingDirectory: web
  - task: StaticSiteDeploy@1
    inputs:
      app_location: web/dist
      output_location: ''
      skip_app_build: true
      deployment_environment: staging
      cloud_static_web_apps_api_token: $(siteDeployToken)
```

## Migrating

See [task-map](../migration/task-map.md).
