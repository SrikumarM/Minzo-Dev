# InstallProvisioningProfile@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.
>
> Tier: T3. Backlog, no date set.

## Purpose

Installs an Apple provisioning profile on a macOS build agent, so that Xcode can sign iOS/macOS
apps with it. The profile comes from the secure-files library or from a path in the checked-out
repository. The task reports the profile's UUID and name as outputs.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | macOS agents. Agent support for macOS: TBD. |
| Automatic demands | `xcode` |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means no alias. `—` in the Default column means no default. `—` in
the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `provisioningProfileLocation` | — | pickList | `secureFiles` | `secureFiles`, `sourceRepository` | Yes | Where the profile comes from. `secureFiles`: the secure-files library. `sourceRepository`: a file in the repository or another path on the agent. |
| `provProfileSecureFile` | — | secureFile | — | A `.mobileprovision` or `.provisionprofile` file in the secure-files library | When `provisioningProfileLocation` = `secureFiles` | Profile to install. |
| `provProfileSourceRepository` | — | filePath | — | — | When `provisioningProfileLocation` = `sourceRepository` | Path of the profile file on the agent. |
| `removeProfile` | — | boolean | `true` | `true`, `false` | No | Remove the installed profile from the agent when the job ends. |

## Outputs

| Output | Description |
|---|---|
| `provisioningProfileUuid` | UUID of the installed profile. |
| `provisioningProfileName` | Name of the installed profile. |

Read them as `$(<stepName>.provisioningProfileUuid)` and `$(<stepName>.provisioningProfileName)`.

## Behaviour

1. The agent gets the profile:
   - `secureFiles`: it fetches `provProfileSecureFile` into `$(Agent.TempDirectory)`, as
     [`SecureFileDownload@1`](SecureFileDownload.md) does.
   - `sourceRepository`: it reads `provProfileSourceRepository`.
2. It decodes the signed profile and reads its UUID and name.
3. It copies the profile into the agent user's provisioning-profiles folder as `<UUID>` plus the
   original extension. A profile with the same UUID is replaced.
4. It sets the outputs.
5. With `removeProfile: true`, the agent deletes the installed profile when the job ends. It
   always deletes a downloaded secure file.
6. The task fails when the file is missing, is not authorised for the pipeline, or is not a
   valid profile.

## Examples

Install a profile from secure files and pass its UUID to Xcode:

```yaml
steps:
  - task: InstallProvisioningProfile@1
    name: profile
    inputs:
      provProfileSecureFile: app-store.mobileprovision
  - script: >-
      xcodebuild -scheme App archive
      PROVISIONING_PROFILE_SPECIFIER="$(profile.provisioningProfileUuid)"
```

Install a development profile kept in the repository, and leave it on the agent:

```yaml
steps:
  - task: InstallProvisioningProfile@1
    inputs:
      provisioningProfileLocation: sourceRepository
      provProfileSourceRepository: $(Build.SourcesDirectory)/signing/dev.mobileprovision
      removeProfile: false
```

## Migrating

See [task-map](../migration/task-map.md).
