# ADR 0042: One task per function; older and compatibility tasks are removed

> Status: Accepted 2026-11-02.

The catalogue listed several tasks for one function: an older form of a task that the source
catalogue had replaced, kept only for completeness. A new installation has no pipelines to keep
working, so the platform keeps one task for each function.

**Removed.** Each name below now fails to compile with a message that names the replacement
("`ShScript@1` was removed; use `BashScript@1`"). The names and replacements live in `removed` in
`internal/server/tasks/catalog.go`.

| Removed | Replacement | What differed |
|---|---|---|
| `ShScript@1` | `BashScript@1` (file mode) | input names (`scriptPath`, `args`, `cwd`, `failOnStandardError`), and the default working folder (the script's folder, not `Build.SourcesDirectory`) |
| `PipelineCacheLegacy@1` | `PipelineCache@1` | a `restoreKeys` hit set `cacheHitVar` to `true`, not `inexact` |
| `InstallNodeLegacy@1` | `InstallNode@1` | `versionSpec` is `version` |
| `InstallDotNetLegacy@1` | `InstallDotNet@1` | the replacement takes every input of the old task and more |
| `NuGetLegacy@1` | `NuGetCli@1` with `command: custom` | free-form `nuget` arguments |
| `NuGetRestoreLegacy@1` | `NuGetCli@1` with `command: restore` | input names; `nuget.exe` comes from `InstallNuGet@1` |
| `MobileAppTestLegacy@1` | `MobileAppTest@1` | input names, all accepted as aliases except `uitestStoreFile` (now `uitestStorePath`) |

Only `ShScript@1` was built; the other six were specification-only (tier Dep), so no agent code
changes for them. `runShScript` and its manifest are deleted.

**Kept.** A task that does something its neighbour cannot stays:

- `BuildArtifactPublish@1` has `MaxArtifactSize`, which `ArtifactPublish@1` lacks.
- `BuildArtifactDownload@1` has `cleanDestinationFolder` and `extractTars`, and always puts an
  artifact in its own subfolder; `ArtifactDownload@1` has none of these.
- `CmdScript@1` runs a batch file and carries its environment into the later steps
  (`modifyEnvironment`); `CommandLine@1` runs only inline text.
- `NuGetPackageRestore@1`, `NuGetPack@1` and `NuGetPush@1` (tier Dep) are the same functions as
  `NuGetCli@1` commands, but their inputs are shaped differently (a feed name instead of a
  connection, other version schemes), so a rename cannot carry them over. They stay as
  specification-only pages until someone decides whether to drop them.

**Migration.** `agenthall-migrate` maps each source task that these pages stood for to the
replacement ([task-map.md](../migration/task-map.md)), applies the input renames in
[input-renames.md](../migration/input-renames.md), and adds a TODO where a rename cannot carry the
difference over (a note that starts with `check`). A rename row applies to every source task that
maps to the platform task; a rename of an input the other source task does not have changes
nothing.

**Alternatives.** Keeping the old names as aliases of the new tasks was rejected: it keeps two names
for one function in the catalogue, the Guide and the plan, which is what this change removes.
