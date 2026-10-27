# WebAppDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Deploys a package or folder to a Windows or Linux web app on a managed app-hosting service. It is the simple form of `CloudWebAppDeploy@1`: fewer inputs, with the deployment method chosen for you.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | TBD. Set by the provider adapter (for example a cloud CLI or SDK on the agent). |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | — | `connection:cloud` | — | — | Yes | Cloud connection for the deployment. |
| `appType` | — | `pickList` | — | `webApp`, `webAppLinux` | Yes | Windows or Linux web app. |
| `appName` | — | `string` | — | — | Yes | Name of an existing web app. |
| `deployToSlotOrASE` | — | `boolean` | `false` | — | No. Shown when `appType` is not empty | Deploy to an existing slot, or to an isolated hosting environment (`ASE`). Both need the resource group. |
| `resourceGroupName` | — | `string` | — | — | Yes. Shown when `deployToSlotOrASE` = `true` | Resource group of the app. Needed for a slot or an isolated environment. |
| `slotName` | — | `string` | `production` | — | Yes. Shown when `deployToSlotOrASE` = `true` | Slot to deploy to. |
| `package` | — | `filePath` | `$(System.DefaultWorkingDirectory)/**/*.zip` | — | Yes | Package or folder to deploy: a zip, a war or jar file, or a folder of build output. |
| `customDeployFolder` | — | `string` | — | — | No. Shown when `package` ends with `.war` | Folder a war file deploys into. Empty uses the war file name. `ROOT` deploys to the site root. |
| `runtimeStack` | — | `pickList` | — | `DOTNETCORE\|10.0`, `DOTNETCORE\|9.0`, `DOTNETCORE\|8.0`, `DOTNETCORE\|7.0`, `DOTNETCORE\|6.0`, `NODE\|24-lts`, `NODE\|22-lts`, `NODE\|20-lts`, `NODE\|18-lts`, `NODE\|16-lts`, `PYTHON\|3.13`, `PYTHON\|3.12`, `PYTHON\|3.11`, `PYTHON\|3.10`, `PYTHON\|3.9`, `PYTHON\|3.8`, `PHP\|8.3`, `PHP\|8.2`, `PHP\|8.1`, `PHP\|8.0`, `JAVA\|21-java21`, `JAVA\|17-java17`, `JAVA\|11-java11`, `JAVA\|8-jre8`, `JBOSSEAP\|8-java17`, `JBOSSEAP\|8-java11`, `JBOSSEAP\|7-java17`, `JBOSSEAP\|7-java11`, `JBOSSEAP\|7-java8`, `TOMCAT\|10.1-java21`, `TOMCAT\|10.1-java17`, `TOMCAT\|10.1-java11`, `TOMCAT\|10.0-java17`, `TOMCAT\|10.0-java11`, `TOMCAT\|10.0-jre8`, `TOMCAT\|9.0-java21`, `TOMCAT\|9.0-java17`, `TOMCAT\|9.0-java11`, `TOMCAT\|9.0-jre8`, `TOMCAT\|8.5-java11`, `TOMCAT\|8.5-jre8` | No. Shown when `appType` = `webAppLinux` | Built-in runtime image and version for a Linux web app. |
| `startUpCommand` | — | `string` | — | — | No. Shown when `appType` = `webAppLinux` | Command that starts a Linux app. |
| `customWebConfig` | — | `multiLine` | — | — | No. Shown when `appType` != `webAppLinux` and `package` does not end with `.war` | Values for a generated `web.config`, for a Python, Node.js, Go or Java app, as `-key value` pairs. |
| `appSettings` | — | `multiLine` | — | — | No | App settings to set, as `-key value` pairs. Quote values that contain spaces. |
| `configurationStrings` | — | `multiLine` | — | — | No | Site configuration settings to set, as `-key value` pairs. |
| `deploymentMethod` | — | `pickList` | `auto` | `auto`, `zipDeploy`, `runFromPackage` | Yes. Shown when `appType` != `webAppLinux` and `appType` is not empty and `package` does not end with `.war` and `package` does not end with `.jar` | `auto` lets the task choose. `zipDeploy` pushes a zip. `runFromPackage` runs the app straight from a read-only zip. |
| `siteContainersConfig` | — | `multiLine` | — | — | No | JSON that defines the site's containers, for a multi-container (sidecar) site. |

## Outputs

| Output | Description |
|---|---|
| `WebAppApplicationUrl` | URL of the app that was deployed. Read it as `$(<stepName>.WebAppApplicationUrl)`. |

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything.
2. Find the app, and the slot when `deployToSlotOrASE` is `true`.
3. Deploy `package` with `deploymentMethod`. A war file goes into `customDeployFolder`.
4. On Linux, set `runtimeStack` and `startUpCommand`. On Windows, generate `web.config` from `customWebConfig` when the app has none.
5. Apply `appSettings`, `configurationStrings` and `siteContainersConfig`.
6. Set `WebAppApplicationUrl`.

## Examples

Deploy a Linux Node.js app:

```yaml
steps:
  - task: WebAppDeploy@1
    inputs:
      cloudConnection: prod-cloud
      appType: webAppLinux
      appName: contoso-node
      package: $(Pipeline.Workspace)/drop/app.zip
      runtimeStack: NODE|22-lts
      startUpCommand: npm start
      appSettings: -NODE_ENV production
```

Deploy to a staging slot on Windows:

```yaml
steps:
  - task: WebAppDeploy@1
    inputs:
      cloudConnection: prod-cloud
      appType: webApp
      appName: contoso-web
      deployToSlotOrASE: true
      resourceGroupName: rg-web-prod
      slotName: staging
      package: $(Pipeline.Workspace)/drop/web.zip
      deploymentMethod: runFromPackage
```

## Migrating

See [task-map](../migration/task-map.md).
