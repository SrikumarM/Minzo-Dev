# InstallJava@1

> Status: implemented after v1, in the second Tier 2 batch (ADR 0028).

> Tier: T2. Implemented after the v1 core.

## Purpose

Makes a JDK available to the rest of the job and sets `JAVA_HOME`. The JDK comes from an
archive in cloud object storage, from an archive on the agent, or from a JDK already
installed on the agent.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

The `CloudStorage` source reads the archive through a `cloud` connection, and the provider
adapter for that connection decides which object store is called. Adapters are backlog. Until
one exists, `jdkSourceOption: CloudStorage` is a compile error.

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `versionSpec` | — | string | `8` | A whole major version, such as `17` or `21` | Yes | JDK major version to put on the path. |
| `jdkArchitectureOption` | — | pickList | — | `x64`, `x86`, `arm64` | Yes | CPU architecture of the JDK. |
| `jdkSourceOption` | — | pickList | — | `CloudStorage`, `LocalDirectory`, `PreInstalled` | Yes | Where the JDK comes from: an archive in cloud object storage, an archive on the agent or in the repository, or a JDK the agent already has. |
| `jdkFile` | — | filePath | — | — | Required when `jdkSourceOption` = `LocalDirectory`. Shown when `jdkSourceOption` = `LocalDirectory`. | Path of the JDK archive, in the repository or on the agent. The archive holds `bin` at its root or inside one top folder. |
| `cloudResourceManagerEndpoint` | — | connection:cloud | — | Name of a `cloud` connection | Required when `jdkSourceOption` = `CloudStorage`. Shown when `jdkSourceOption` = `CloudStorage`. | Connection used to read the storage account. |
| `cloudStorageAccountName` | — | string | — | — | Required when `jdkSourceOption` = `CloudStorage`. Shown when `jdkSourceOption` = `CloudStorage`. | Storage account that holds the archive. |
| `cloudContainerName` | — | string | — | — | Required when `jdkSourceOption` = `CloudStorage`. Shown when `jdkSourceOption` = `CloudStorage`. | Container, or bucket, inside that account. |
| `cloudCommonVirtualFile` | — | string | — | — | Required when `jdkSourceOption` = `CloudStorage`. Shown when `jdkSourceOption` = `CloudStorage`. | Path of the archive inside the container. |
| `jdkDestinationDirectory` | — | filePath | — | — | Required when `jdkSourceOption` != `PreInstalled`. Shown when `jdkSourceOption` != `PreInstalled`. | Folder to extract the JDK into. |
| `cloudResourceGroupName` | — | string | — | — | No. Shown when `jdkSourceOption` = `CloudStorage`. | Resource group of the storage account, for providers that group resources. |
| `cleanDestinationDirectory` | — | boolean | `true` | `true`, `false` | No. Shown when `jdkSourceOption` != `PreInstalled`. | Empty `jdkDestinationDirectory` before extracting. |
| `createExtractDirectory` | — | boolean | `true` | `true`, `false` | No. Shown when `jdkSourceOption` != `PreInstalled`. | Extract into a new subfolder named after the version and architecture. With `false`, the JDK lands straight in `jdkDestinationDirectory`. |

## Outputs

None.

## Behaviour

1. `jdkSourceOption: PreInstalled`: look for an environment variable of the form
   `JAVA_HOME_<versionSpec>_<ARCH>`, such as `JAVA_HOME_17_X64`. The agent reads it from the
   job's variables first, then from its own process environment: set it in the agent
   service's environment, or as a pipeline variable. The task fails when it is missing.
2. `jdkSourceOption: LocalDirectory`: use `jdkFile` as the archive.
3. `jdkSourceOption: CloudStorage`: download `cloudCommonVirtualFile` from the container,
   through the provider adapter, into `$(Agent.TempDirectory)`.
4. For an archive source:
   1. With `cleanDestinationDirectory: true`, empty `jdkDestinationDirectory`.
   2. Extract the archive into `jdkDestinationDirectory`, or into a new subfolder
      `JAVA_HOME_<versionSpec>_<ARCH>` of it when `createExtractDirectory: true`. Supported
      archive formats: zip, tar, tar.gz and tar.bz2, read from the file's header.
   3. Use the folder that contains `bin` as the JDK home: the extraction folder or its one
      top folder, or `Contents/Home` in it, where a macOS JDK has it.
   4. The JDK is not copied into the tool cache. To keep it between jobs, extract it under
      `$(Agent.ToolsDirectory)` with `cleanDestinationDirectory: false`.
5. Set `JAVA_HOME` and `JAVA_HOME_<versionSpec>_<ARCH>`, and prepend `$JAVA_HOME/bin` to
   `PATH`, for the later steps of the job.
6. The task fails when the source cannot be read, the archive holds no `bin` folder, or the
   extraction fails.

The JDK always comes from the user's own source. The task never downloads a JDK from a vendor
site, so it does not use the externals mirror.

## Examples

Use a JDK that is already on the agent:

```yaml
steps:
  - task: InstallJava@1
    inputs:
      versionSpec: '17'
      jdkArchitectureOption: x64
      jdkSourceOption: PreInstalled
  - script: java -version
```

Unpack a JDK archive that the repository stores:

```yaml
steps:
  - task: InstallJava@1
    inputs:
      versionSpec: '21'
      jdkArchitectureOption: x64
      jdkSourceOption: LocalDirectory
      jdkFile: $(Build.SourcesDirectory)/tools/jdk-21_linux-x64_bin.tar.gz
      jdkDestinationDirectory: $(Agent.ToolsDirectory)/java
      cleanDestinationDirectory: false
```

## Migrating

See [task-map](../migration/task-map.md).
