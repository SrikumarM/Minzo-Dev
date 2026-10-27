# MachineImageBuild@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog; no provider ships in v1.

## Purpose

Builds a machine image with Packer. The task can generate the template, which installs a deployment package on a base image, or it can run your own template.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Connection | A `connection:cloud` connection. Its provider adapter makes the cloud calls. |
| Automatic demands | Packer on the agent, or installed at `packerVersion`. Other demands: TBD by the provider adapter. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
"Shown when" gives the condition under which the input applies. A hidden input is ignored.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `templateType` | — | `pickList` | `builtin` | `builtin`, `custom` | Yes | Let the task generate the Packer template (`builtin`), or use your own (`custom`). |
| `customTemplateLocation` | — | `filePath` | — | — | Yes. Shown when `templateType` = `custom` | Path to your Packer template. |
| `customTemplateParameters` | — | `multiLine` | `{}` | — | No. Shown when `templateType` = `custom` | Values for your template's variables, as JSON. |
| `ConnectedServiceName` | — | `connection:cloud` | — | — | Yes. Shown when `templateType` = `builtin` | Cloud connection used to build and store the image. |
| `isManagedImage` | — | `boolean` | `true` | — | No. Shown when `templateType` = `builtin` | Create a managed disk image, not a plain disk file. |
| `managedImageName` | — | `string` | — | — | Yes. Shown when `isManagedImage` = `true` and `templateType` = `builtin` | Name of the managed image. |
| `location` | — | `string` | — | — | Yes. Shown when `templateType` = `builtin` | Region that stores the image. The temporary build machine runs here too. |
| `storageAccountName` | — | `string` | — | — | Yes. Shown when `templateType` = `builtin` | Storage account for the image, in that region. |
| `cloudResourceGroup` | — | `string` | — | — | Yes. Shown when `templateType` = `builtin` | Resource group of the storage account. |
| `baseImageSource` | — | `pickList` | `default` | `default`, `customVhd` | Yes. Shown when `templateType` = `builtin` | Start from a gallery image (`default`) or from your own disk image URL (`customVhd`). |
| `baseImage` | — | `pickList` | `WindowsServer:WindowsServer:2012-R2-Datacenter:windows` | `WindowsServer:WindowsServer:2012-R2-Datacenter:windows`, `WindowsServer:WindowsServer:2016-Datacenter:windows`, `WindowsServer:WindowsServer:2012-Datacenter:windows`, `WindowsServer:WindowsServer:2008-R2-SP1:windows`, `Canonical:UbuntuServer:14.04.4-LTS:linux`, `Canonical:UbuntuServer:16.04-LTS:linux`, `Canonical:UbuntuServer:18.04-LTS:linux`, `RedHat:RHEL:7.2:linux`, `RedHat:RHEL:6.8:linux`, `OpenLogic:CentOS:7.2:linux`, `OpenLogic:CentOS:6.8:linux`, `credativ:Debian:8:linux`, `credativ:Debian:7:linux`, `SUSE:openSUSE-Leap:42.2:linux`, `SUSE:SLES:12-SP2:linux`, `SUSE:SLES:11-SP4:linux` | Yes. Shown when `baseImageSource` = `default` and `templateType` = `builtin` | Gallery image to start from, as `publisher:offer:sku:os`. |
| `customImageUrl` | — | `string` | — | — | Yes. Shown when `baseImageSource` = `customVhd` and `templateType` = `builtin` | URL of your base disk image. |
| `customImageOSType` | — | `pickList` | `windows` | `windows`, `linux` | Yes. Shown when `baseImageSource` = `customVhd` and `templateType` = `builtin` | Operating system of your base image. |
| `packagePath` | — | `filePath` | — | — | Yes. Shown when `templateType` = `builtin` | Folder with the deployment package, relative to the working directory. Patterns are allowed. |
| `deployScriptPath` | — | `string` | — | — | Yes. Shown when `templateType` = `builtin` | Script inside the package that installs it: PowerShell on Windows, shell on Linux. |
| `deployScriptArguments` | — | `string` | — | — | No. Shown when `templateType` = `builtin` | Arguments for that script. |
| `canDeleteTempFolder` | — | `boolean` | `false` | — | No. Shown when `templateType` = `builtin` | Delete the temporary folder on the build machine afterwards. |
| `additionalBuilderParameters` | — | `multiLine` | `{"vm_size":"Standard_D3_v2"}` | — | No. Shown when `templateType` = `builtin` | Extra builder settings for the generated template, as JSON. |
| `skipTempFileCleanupDuringVMDeprovision` | — | `boolean` | `true` | — | No. Shown when `templateType` = `builtin` | Do not delete uploaded temporary files when the build machine is generalised. |
| `packerVersion` | — | `string` | — | — | No. Shown when `templateType` = `custom` | Packer version to install. Custom templates only. |
| `imageUri` | — | `string` | — | — | No | Name of a variable that receives the image URL (plain disk) or the image name (managed image). |
| `imageId` | — | `string` | — | — | No | Name of a variable that receives the new image's resource ID. Managed images only. |

## Outputs

None declared. `imageUri` and `imageId` name the variables that the task sets.

## Behaviour

1. With `templateType: builtin`, resolve the cloud connection and ask its provider adapter for the builder settings. With no adapter, the task fails before it changes anything.
2. Install Packer at `packerVersion` when it is set and missing.
3. Generate the template from the base image, the package and the deploy script, or take `customTemplateLocation` with `customTemplateParameters`.
4. Run `packer build`. A non-zero exit fails the task.
5. Set the variables named in `imageUri` and `imageId`.

## Examples

Bake an image with the generated template:

```yaml
steps:
  - task: MachineImageBuild@1
    inputs:
      templateType: builtin
      ConnectedServiceName: prod-cloud
      isManagedImage: true
      managedImageName: web-$(Build.BuildNumber)
      location: westeurope
      storageAccountName: contosoimages
      cloudResourceGroup: rg-images
      baseImageSource: default
      baseImage: Canonical:UbuntuServer:18.04-LTS:linux
      packagePath: $(Pipeline.Workspace)/drop
      deployScriptPath: deploy/install.sh
      imageUri: machineImageUrl
```

Run your own Packer template:

```yaml
steps:
  - task: MachineImageBuild@1
    inputs:
      templateType: custom
      customTemplateLocation: images/web.pkr.json
      customTemplateParameters: '{"version":"$(Build.BuildNumber)"}'
      packerVersion: 1.11.2
```

## Migrating

See [task-map](../migration/task-map.md).
