# Examples

> Status: every pipeline and template here compiles in v1. `plugins/` is a plugin task, built after v1.
> `TestExamples` (`internal/server/compiler/examples_test.go`) checks each one against a stored
> golden Plan, and the checks test reads `environment-checks/production.json`.

These examples show the pipeline language and the deployment model end to end. They are
written for engineers who are moving a team's pipelines onto the platform or writing
central templates.

## Layout

The examples model **two git repositories**. Application repos (`dotnet-iis-app/`,
`docker-api-app/`, …) stay thin. The central **template repo** (`templates-repo/`) holds the
reusable stages, steps and scripts. App pipelines reference it through
`resources.repositories` with the alias `templates`.

| Path | Shape | What it demonstrates |
|---|---|---|
| [hello-world/pipeline.yml](hello-world/pipeline.yml) | `steps:` root | Smallest pipeline, macros, `##mz[task.setvariable]`, log groups |
| [dotnet-iis-app/pipeline.yml](dotnet-iis-app/pipeline.yml) | `extends:` | Thin app pipeline, template repo pinned to a tag, runtime parameter that picks the rollout size |
| [templates-repo/pipelines/dotnet-iis.yml](templates-repo/pipelines/dotnet-iis.yml) | extends template | Typed `object` parameter, `${{ each }}` over environments, variable template + library group |
| [templates-repo/stages/build-dotnet.yml](templates-repo/stages/build-dotnet.yml) | stage template | Build on a host agent selected by `demands`, `FileArchive@1`, immutable `publish` |
| [templates-repo/stages/deploy-iis.yml](templates-repo/stages/deploy-iis.yml) | stage template | Deployment job on environment VM resources, **rolling** `maxParallel`, all lifecycle hooks, `on.failure` rollback, `lockBehavior` |
| [templates-repo/steps/iis-deploy-task.yml](templates-repo/steps/iis-deploy-task.yml) | step template | The same deploy with built-in `IISSiteDeploy@1` and its output variable |
| [templates-repo/steps/with-timing.yml](templates-repo/steps/with-timing.yml) | step template | `stepList` parameter, `${{ insert }}` |
| [templates-repo/stages/deploy-docker.yml](templates-repo/stages/deploy-docker.yml) | stage template | `${{ if }}/${{ else }}` choosing **runOnce** or **rolling**, explicit secret mapping |
| [templates-repo/jobs/trivy-scan.yml](templates-repo/jobs/trivy-scan.yml) | job template | Scan the code and the pushed image on **one agent that has Trivy**, and let the deploy job depend on it. That agent needs `trivy`, `git` and the `docker` command; no other agent needs Trivy |
| [templates-repo/scripts/](templates-repo/scripts/) | scripts | Git-versioned deploy and rollback scripts (`.ps1` for IIS, `.sh` for Docker) |
| [docker-api-app/pipeline.yml](docker-api-app/pipeline.yml) | `stages:` root | Stage-template form `- template: …@templates`, `Docker@1`, runOnce to staging, `25%` rolling to production |
| [library-ci/pipeline.yml](library-ci/pipeline.yml) | `jobs:` root | Matrix + `maxParallel` with matrix variables in `pool`, output variables across jobs, `$[ ]` runtime expression |
| [nightly-db-maintenance/pipeline.yml](nightly-db-maintenance/pipeline.yml) | `stages:` root | `schedules`, pipeline-resource trigger, `pool: server` with `ManualApproval@1` + `Wait@1`, demands |
| [plugins/webhook-notify/](plugins/webhook-notify/) | plugin bundle | `task.yaml` manifest + Node handler using the task SDK. Import it with `minzo-server task import` ([../docs/plugin-sdk.md](../docs/plugin-sdk.md)) |
| [environment-checks/production.json](environment-checks/production.json) | admin API payload | Production checks: branch control, required template, **approval**, exclusive lock |
| [../deploy/client/cloud-init.yaml](../deploy/client/cloud-init.yaml), [../deploy/client/user-data.ps1](../deploy/client/user-data.ps1) | bootstrap | Linux and Windows agent auto-registration into a pool + environment |

## How the production flow works with these files

1. A push to `main` in the app repo fires the webhook. The server pins `templates` to the
   SHA of `refs/tags/v3.2.0` and compiles `pipeline.yml` together with the template files.
2. **Build** runs on a `linux-docker-builds` agent that has the .NET SDK (`demands: [ dotnet ]`) and
   publishes `drop/MyProdDotNetApp.zip` to object storage. The artifact is immutable.
3. **Deploy_staging** rolls out to every agent registered in environment `staging` with tag
   `iis`.
4. **Deploy_production** waits in **Pending Approval** because of the checks in
   `environment-checks/production.json`. A Release Manager opens the run page and clicks **Approve**.
5. The rolling deployment updates `maxParallel` servers at a time. On each server it runs
   `preDeploy`, `deploy` (repo script), `routeTraffic` (start app pool) and
   `postRouteTraffic` (health check).
6. If any server fails, the remaining batches are skipped and `on.failure` runs
   `iis-standard-rollback.ps1` on the failed server.
7. To roll back later, open an earlier successful run and choose **Rerun** on its deploy stage. The
   same run gets a new attempt of that stage only, so nothing is built again and it deploys that
   run's historic `drop` package. Approval is still required.

## Conventions used

- The default pipeline file name is `pipeline.yml`. It is configurable per pipeline.
- Secrets (`REGISTRY_TOKEN`, `MaintenanceDbUrl`) live in library variable
  groups. They reach a script only through an explicit `env:` mapping.
- Image references point at an internal registry (`registry.internal/*`).
- Every pipeline here uses only v1 features. Container jobs, plugin tasks and the tier 2 and 3
  tasks came after v1 and are built, but no pipeline here uses them.
- The IIS site and its app pool share the application name.
- Deploy stages never read Build-stage output variables. Their inputs come from the artifact or
  from parameters, so a deploy stage can be rerun on its own.
