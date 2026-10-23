# CloudWebAppDeploy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Deploys a web, API, mobile or function app to a managed app-hosting service, on Windows, on Linux or as a container. It can target a slot, run config transforms and variable substitution, change app settings, and run a script on the service after the deployment. It can sign in with a cloud connection or with a publish profile file.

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
| `ConnectionType` | — | `pickList` | `CloudRM` | `CloudRM`, `PublishProfile` | Yes | Sign in with a cloud connection (`CloudRM`) or with a publish profile file. |
| `cloudConnection` | `ConnectedServiceName` | `connection:cloud` | — | — | Yes. Shown when `ConnectionType` = `CloudRM` | Cloud connection for the deployment. |
| `PublishProfilePath` | — | `filePath` | `$(System.DefaultWorkingDirectory)/**/*.pubxml` | — | Yes. Shown when `ConnectionType` = `PublishProfile` | Path to the publish profile (`.pubxml`). |
| `PublishProfilePassword` | — | `string` | — | — | Yes. Shown when `ConnectionType` = `PublishProfile` | Password from the publish profile. Use a secret variable. |
| `appType` | `WebAppKind` | `pickList` | `webApp` | `webApp`, `webAppLinux`, `webAppContainer`, `webAppHyperVContainer`, `functionApp`, `functionAppLinux`, `functionAppContainer`, `apiApp`, `mobileApp` | Yes. Shown when `ConnectionType` = `CloudRM` | Kind of app: Windows or Linux web app, Linux or Windows container, function app, API app or mobile app. For function apps, prefer `FunctionAppDeploy@1`. |
| `WebAppName` | — | `string` | — | — | Yes. Shown when `ConnectionType` = `CloudRM` | Name of an existing app. |
| `deployToSlotOrASE` | `DeployToSlotOrASEFlag` | `boolean` | `false` | — | No. Shown when `ConnectionType` = `CloudRM` and `appType` is not empty | Deploy to an existing slot, or to an isolated hosting environment (`ASE`). Both need the resource group. |
| `ResourceGroupName` | — | `string` | — | — | Yes. Shown when `deployToSlotOrASE` = `true` | Resource group of the app. Needed for a slot or an isolated environment. |
| `SlotName` | — | `string` | `production` | — | Yes. Shown when `deployToSlotOrASE` = `true` | Slot to deploy to. |
| `DockerNamespace` | — | `string` | — | — | Yes. Shown when `appType` = `webAppContainer` or `appType` = `functionAppContainer` or `appType` = `webAppHyperVContainer` | Registry host or namespace of the image, such as `registry.example.com`. |
| `DockerRepository` | — | `string` | — | — | Yes. Shown when `appType` = `webAppContainer` or `appType` = `functionAppContainer` or `appType` = `webAppHyperVContainer` | Repository of the image. |
| `DockerImageTag` | — | `string` | — | — | No. Shown when `appType` = `webAppContainer` or `appType` = `functionAppContainer` or `appType` = `webAppHyperVContainer` | Image tag. The full image name is `{namespace}/{repository}:{tag}`. |
| `VirtualApplication` | — | `string` | — | — | No. Shown when `appType` != `webAppLinux` and `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` and `appType` != `functionApp` and `appType` != `functionAppLinux` and `appType` is not empty | Virtual application path inside the site, set up on the service first. Empty deploys to the site root. |
| `packageForLinux` | `Package` | `filePath` | `$(System.DefaultWorkingDirectory)/**/*.zip` | — | Yes. Shown when `ConnectionType` = `PublishProfile` or `appType` = `webApp` or `appType` = `apiApp` or `appType` = `functionApp` or `appType` = `mobileApp` or `appType` = `webAppLinux` or `appType` = `functionAppLinux` | Package or folder to deploy: a zip, a war or jar file, or a folder of build output. |
| `RuntimeStack` | — | `pickList` | — | `DOTNETCORE\|10.0`, `DOTNETCORE\|9.0`, `DOTNETCORE\|8.0`, `DOTNETCORE\|7.0`, `DOTNETCORE\|6.0`, `NODE\|22-lts`, `NODE\|20-lts`, `NODE\|18-lts`, `NODE\|16-lts`, `PYTHON\|3.13`, `PYTHON\|3.12`, `PYTHON\|3.11`, `PYTHON\|3.10`, `PYTHON\|3.9`, `PYTHON\|3.8`, `PHP\|8.3`, `PHP\|8.2`, `PHP\|8.1`, `PHP\|8.0`, `JAVA\|21-java21`, `JAVA\|17-java17`, `JAVA\|11-java11`, `JAVA\|8-jre8`, `JBOSSEAP\|8-java17`, `JBOSSEAP\|8-java11`, `JBOSSEAP\|7-java17`, `JBOSSEAP\|7-java11`, `JBOSSEAP\|7-java8`, `TOMCAT\|10.1-java21`, `TOMCAT\|10.1-java17`, `TOMCAT\|10.1-java11`, `TOMCAT\|10.0-java17`, `TOMCAT\|10.0-java11`, `TOMCAT\|10.0-jre8`, `TOMCAT\|9.0-java21`, `TOMCAT\|9.0-java17`, `TOMCAT\|9.0-java11`, `TOMCAT\|9.0-jre8`, `TOMCAT\|8.5-java11`, `TOMCAT\|8.5-jre8` | No. Shown when `appType` = `webAppLinux` | Framework and version for a Linux web app. |
| `RuntimeStackFunction` | — | `pickList` | — | `DOTNET\|2.2`, `DOTNET\|3.1`, `JAVA\|8`, `JAVA\|11`, `NODE\|8`, `NODE\|10`, `NODE\|12`, `NODE\|14`, `NODE\|20`, `NODE\|22`, `PYTHON\|3.6`, `PYTHON\|3.7`, `PYTHON\|3.8` | No. Shown when `appType` = `functionAppLinux` | Framework and version for a Linux function app. |
| `StartupCommand` | — | `string` | — | — | No. Shown when `appType` = `webAppLinux` or `appType` = `webAppContainer` or `appType` = `functionAppContainer` or `appType` = `functionAppLinux` or `appType` = `webAppHyperVContainer` | Command that starts the app, such as `dotnet app.dll`. |
| `ScriptType` | — | `pickList` | — | `Inline Script`, `File Path` | No. Shown when `ConnectionType` = `CloudRM` and `appType` is not empty and `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` | Run a script on the service after a successful deployment: inline, or from a file. |
| `InlineScript` | — | `multiLine` | `:: You can provide your deployment commands here. One command per line.` | — | Yes. Shown when `ScriptType` = `Inline Script` and `ConnectionType` = `CloudRM` and `appType` is not empty and `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` | Commands of the post-deployment script, one per line. |
| `ScriptPath` | — | `filePath` | — | — | Yes. Shown when `ScriptType` = `File Path` and `ConnectionType` = `CloudRM` and `appType` is not empty and `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` | Path to the post-deployment script. |
| `WebConfigParameters` | — | `multiLine` | — | — | No. Shown when `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` and `appType` != `webAppLinux` and `appType` != `functionAppLinux` and `Package` does not end with `.war` | Values for a generated `web.config`, for a Python, Node.js, Go or Java app that has none, as `-key value` pairs. |
| `AppSettings` | — | `multiLine` | — | — | No. Shown when `ConnectionType` = `CloudRM` | App settings to set, as `-key value` pairs. Quote values that contain spaces. |
| `ConfigurationSettings` | — | `multiLine` | — | — | No. Shown when `ConnectionType` = `CloudRM` | Site configuration settings to set, as `-key value` pairs. |
| `enableCustomDeployment` | `UseWebDeploy` | `boolean` | `false` | — | No. Shown when `ConnectionType` = `CloudRM` and `appType` != `webAppLinux` and `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` and `appType` != `functionAppLinux` and `appType` is not empty and `Package` does not end with `.war` and `Package` does not end with `.jar` | Pick the deployment method yourself in `DeploymentType`. Otherwise the task picks one. |
| `DeploymentType` | — | `pickList` | `webDeploy` | `webDeploy`, `zipDeploy`, `runFromZip` | Yes. Shown when `enableCustomDeployment` = `true` and `ConnectionType` = `CloudRM` and `appType` != `webAppLinux` and `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` and `appType` != `functionAppLinux` and `appType` is not empty and `Package` does not end with `.war` and `Package` does not end with `.jar` | Method for Windows apps: web deploy, zip deploy, or run from a zip package. |
| `TakeAppOfflineFlag` | — | `boolean` | `true` | — | No. Shown when `enableCustomDeployment` = `true` and `DeploymentType` != `runFromZip` and `ConnectionType` = `CloudRM` and `appType` != `webAppLinux` and `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` and `appType` != `functionAppLinux` and `appType` is not empty and `Package` does not end with `.war` and `Package` does not end with `.jar` | Put `app_offline.htm` in the site root while files sync. |
| `SetParametersFile` | — | `filePath` | — | — | No. Shown when `enableCustomDeployment` = `true` and `DeploymentType` = `webDeploy` and `ConnectionType` = `CloudRM` and `appType` != `webAppLinux` and `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` and `appType` != `functionAppLinux` and `appType` is not empty and `Package` does not end with `.war` and `Package` does not end with `.jar` | Path to a `SetParameters.xml` file for web deploy. |
| `RemoveAdditionalFilesFlag` | — | `boolean` | `false` | — | No. Shown when `enableCustomDeployment` = `true` and `DeploymentType` = `webDeploy` and `ConnectionType` = `CloudRM` and `appType` != `webAppLinux` and `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` and `appType` != `functionAppLinux` and `appType` is not empty and `Package` does not end with `.war` and `Package` does not end with `.jar` | Delete files on the service that are not in the package. |
| `ExcludeFilesFromAppDataFlag` | — | `boolean` | `true` | — | No. Shown when `enableCustomDeployment` = `true` and `DeploymentType` = `webDeploy` and `ConnectionType` = `CloudRM` and `appType` != `webAppLinux` and `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` and `appType` != `functionAppLinux` and `appType` is not empty and `Package` does not end with `.war` and `Package` does not end with `.jar` | Leave the `App_Data` folder alone. |
| `AdditionalArguments` | — | `string` | `-retryAttempts:6 -retryInterval:10000` | — | No. Shown when `enableCustomDeployment` = `true` and `DeploymentType` = `webDeploy` and `ConnectionType` = `CloudRM` and `appType` != `webAppLinux` and `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` and `appType` != `functionAppLinux` and `appType` is not empty and `Package` does not end with `.war` and `Package` does not end with `.jar` | Extra web deploy arguments, as `-key:value`. |
| `RenameFilesFlag` | — | `boolean` | `true` | — | No. Shown when `enableCustomDeployment` = `true` and `DeploymentType` = `webDeploy` and `ConnectionType` = `CloudRM` and `appType` != `webAppLinux` and `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` and `appType` != `functionAppLinux` and `appType` is not empty and `Package` does not end with `.war` and `Package` does not end with `.jar` | Let web deploy rename locked files, by setting `MSDEPLOY_RENAME_LOCKED_FILES=1` on the app. |
| `enableXmlTransform` | `XmlTransformation` | `boolean` | `false` | — | No. Shown when `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` and `appType` != `webAppLinux` and `appType` != `functionAppLinux` and `Package` does not end with `.war` | Run the `*.Release.config` and `*.<environment>.config` XDT transforms on `*.config` files. |
| `enableXmlVariableSubstitution` | `XmlVariableSubstitution` | `boolean` | `false` | — | No. Shown when `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` and `appType` != `webAppLinux` and `appType` != `functionAppLinux` and `Package` does not end with `.war` | Replace values in the `appSettings`, `applicationSettings` and `connectionStrings` sections with matching variables. |
| `JSONFiles` | — | `multiLine` | — | — | No. Shown when `appType` != `webAppContainer` and `appType` != `webAppHyperVContainer` and `appType` != `functionAppContainer` and `appType` != `webAppLinux` and `appType` != `functionAppLinux` and `Package` does not end with `.war` | JSON files to substitute variables into, one per line, relative to the package root. |
| `DeploymentTypeLinux` | — | `pickList` | `oneDeploy` | `oneDeploy`, `zipDeploy` | Yes. Shown when `ConnectionType` = `CloudRM` and `appType` = `webAppLinux` | Method for Linux web apps: one-deploy, or zip deploy. |
| `CleanDeploymentFlag` | — | `boolean` | `true` | — | No. Shown when `DeploymentTypeLinux` = `oneDeploy` and `ConnectionType` = `CloudRM` and `appType` = `webAppLinux` | With one-deploy, remove files that are not in the package (a clean sync). |

The transform and substitution inputs use the `ConfigTransform@1` engine. See [ConfigTransform.md](ConfigTransform.md).

## Outputs

| Output | Description |
|---|---|
| `WebAppApplicationUrl` | URL of the app that was deployed. Read it as `$(<stepName>.WebAppApplicationUrl)`. |

## Behaviour

1. Resolve the cloud connection and pass the request to its provider adapter. With no adapter installed, the task fails before it changes anything. With `ConnectionType: PublishProfile`, read the target and credentials from the profile instead.
2. Find the app, and the slot when `deployToSlotOrASE` is `true`.
3. For a container app type, set the image `{DockerNamespace}/{DockerRepository}:{DockerImageTag}` and `StartupCommand`, then go to step 6.
4. Copy the package to a temporary folder. Run the XML transform, the XML substitution and the `JSONFiles` substitution on it.
5. Deploy the files with the chosen method. With web deploy, `TakeAppOfflineFlag`, `RemoveAdditionalFilesFlag`, `ExcludeFilesFromAppDataFlag` and `RenameFilesFlag` apply.
6. Apply `AppSettings` and `ConfigurationSettings`, and the runtime stack and startup command on Linux.
7. Run the post-deployment script on the service, when `ScriptType` is set. A non-zero exit fails the task.
8. Set `WebAppApplicationUrl`.

## Examples

Deploy a zip to a Windows web app slot, with JSON substitution:

```yaml
steps:
  - task: CloudWebAppDeploy@1
    name: web
    inputs:
      ConnectionType: CloudRM
      cloudConnection: prod-cloud
      appType: webApp
      WebAppName: contoso-web
      deployToSlotOrASE: true
      ResourceGroupName: rg-web-prod
      SlotName: staging
      packageForLinux: $(Pipeline.Workspace)/drop/web.zip
      JSONFiles: appsettings.json
      enableCustomDeployment: true
      DeploymentType: webDeploy
      TakeAppOfflineFlag: true
  - script: echo "Staging is at $(web.WebAppApplicationUrl)"
```

Deploy a container image to a Linux container app:

```yaml
steps:
  - task: CloudWebAppDeploy@1
    inputs:
      cloudConnection: prod-cloud
      appType: webAppContainer
      WebAppName: contoso-api
      DockerNamespace: registry.example.com
      DockerRepository: contoso/api
      DockerImageTag: $(Build.BuildId)
```

## Migrating

See [task-map](../migration/task-map.md).
