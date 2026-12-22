# InstallProvisioningProfile@1

> Status: implemented after v1, in batch macOS (ADR 0028). Not yet run on a real Mac: its tests run it against a fake `security` program (TD-212).
>
> Tier: T3. Implemented after the v1 core.

## Purpose

Installs an Apple provisioning profile on a macOS build agent, so that Xcode can sign iOS/macOS
apps with it. The profile comes from the secure-files library or from a path in the checked-out
repository. The task reports the profile's UUID and name as outputs.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | macOS agents only ([agents.md](../agents.md#macos-install)). On another agent the step fails. |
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
   - `secureFiles`: it fetches `provProfileSecureFile` into `$(Agent.TempDirectory)` under a name
     of its own, as [`SecureFileDownload@1`](SecureFileDownload.md) fetches a file, and deletes
     it when the step ends.
   - `sourceRepository`: it reads `provProfileSourceRepository`, relative to the repository
     root.

   The file name must end in `.mobileprovision` or `.provisionprofile`.
2. It decodes the signed profile with `security cms -D -i` and reads `UUID` and `Name` from the
   property list. A UUID that is not hex digits and dashes fails the task, because it names the
   installed file.
3. It copies the profile as `<UUID>` plus the original extension into both provisioning-profile
   folders of the agent's user: `~/Library/MobileDevice/Provisioning Profiles`, which Xcode 15
   and earlier read, and `~/Library/Developer/Xcode/UserData/Provisioning Profiles`, which Xcode
   16 and later read. A profile with the same UUID is replaced.
4. It sets the outputs.
5. With `removeProfile: true`, the agent deletes both copies when the job ends. A copy whose
   file was there before the step, from an earlier install, is overwritten but left in place.
6. The task fails when the file is missing, is not authorised for the pipeline (its
   pipeline permissions, branch control or approval, [environments-and-approvals.md](../environments-and-approvals.md#checks-on-secure-files)), or is not a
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
