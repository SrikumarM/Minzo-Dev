# DeleteFiles@1

> Status: design specification (Phase A). Not implemented yet.

## Purpose

Deletes the files and folders under a source folder that match a set of glob patterns. It can
also remove the source folder itself.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. The task is built into the agent. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Allowed values column means any value.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `sourceFolder` | filePath | TBD | — | TBD | Folder the patterns are matched against. |
| `contents` | multiLine | TBD | minimatch patterns, one per line. A line that starts with `!` excludes. | TBD | Files and folders to delete. |
| `removeSourceFolder` | boolean | TBD | `true`, `false` | No | Delete `sourceFolder` itself after the matched items. |
| `removeDotFiles` | boolean | TBD | `true`, `false` | No | Let the patterns match names that start with `.`. |

## Outputs

None.

## Behaviour

1. Match `contents` against the items under `sourceFolder`. Lines that start with `!` remove
   items from the match. Names that start with `.` match only when `removeDotFiles: true`.
2. Delete each matched file. A matched folder is deleted with everything in it.
3. With `removeSourceFolder: true`, delete `sourceFolder` too.
4. No item matches: the task does nothing. Whether it then succeeds or warns: TBD.
5. The task fails when an item cannot be deleted. Retry behaviour: TBD.

## Examples

Remove test output and logs before packaging:

```yaml
steps:
  - task: DeleteFiles@1
    displayName: Remove test output
    inputs:
      sourceFolder: $(Build.SourcesDirectory)
      contents: |
        **/TestResults
        **/*.log
```

Clear a scratch folder, dot files included, and remove the folder:

```yaml
steps:
  - task: DeleteFiles@1
    inputs:
      sourceFolder: $(Agent.TempDirectory)/unpack
      contents: '**'
      removeDotFiles: true
      removeSourceFolder: true
```

## Shorthand

None.

## Migrating

See [docs/migration/README.md](../migration/README.md).
