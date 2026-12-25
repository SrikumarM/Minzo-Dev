# FileDelete@1

> Status: implemented in milestone M12.

> Tier: T1. Implemented in v1.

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

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `SourceFolder` | — | filePath | — | — | No | Folder the patterns are matched against. Empty means `$(Build.SourcesDirectory)`. |
| `Contents` | — | multiLine | `myFileShare` | minimatch patterns, one per line. A line that starts with `!` excludes. | Yes | Files and folders to delete. Lines are applied one after another. The default is a placeholder name; always set your own patterns. |
| `RemoveSourceFolder` | — | boolean | `false` | `true`, `false` | No | Delete `SourceFolder` itself after the matched items. To remove a whole folder, set this and use `Contents: '*'`. |
| `RemoveDotFiles` | — | boolean | `false` | `true`, `false` | No | Let the patterns match names that start with `.`, such as `.git`. Without it, such names match only a pattern that names the dot itself, such as `.*`. |

## Outputs

| Output | Description |
|---|---|
| `changed` | *Extension.* `true` when the task deleted an item or `SourceFolder`, otherwise `false`. Read it as `$(<stepName>.changed)`. |

## Behaviour

1. Match `Contents` against the items under `SourceFolder`, or under
   `$(Build.SourcesDirectory)` when `SourceFolder` is empty. Lines apply in order, and a line
   that starts with `!` removes items that earlier lines matched. `\` reads as `/`, and a
   Windows agent ignores case. Names that start with `.` match a wildcard only when
   `RemoveDotFiles: true`.
2. Delete each matched file. A matched folder is deleted with everything in it. A link is
   deleted, never its target. A read-only item is deleted too.
3. With `RemoveSourceFolder: true`, delete `SourceFolder` too. A `SourceFolder` that does not
   exist is nothing to delete.
4. No item matches: the task logs that nothing was deleted and succeeds.
5. The task fails when an item cannot be deleted. It does not try again.

Input names match case-insensitively, so `contents` and `Contents` are the same input.

## Examples

Remove test output and logs before packaging:

```yaml
steps:
  - task: FileDelete@1
    displayName: Remove test output
    inputs:
      SourceFolder: $(Build.SourcesDirectory)
      Contents: |
        **/TestResults
        **/*.log
```

Clear a scratch folder, dot files included, and remove the folder:

```yaml
steps:
  - task: FileDelete@1
    inputs:
      SourceFolder: $(Agent.TempDirectory)/unpack
      Contents: '*'
      RemoveDotFiles: true
      RemoveSourceFolder: true
```

## Migrating

See [task-map](../migration/task-map.md).
