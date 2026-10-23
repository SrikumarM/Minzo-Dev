# SymbolsPublish@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Svc. Needs a platform service that does not exist yet; backlog.

> Needs the platform's **symbol store**, which is backlog. Until it exists, only
> `SymbolServerType: FileShare` can work.

## Purpose

Finds debug symbol files, writes source-server data into them so a debugger can fetch the
exact sources, and publishes them to the platform's symbol store or to a file share.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS. Source indexing and file-share publishing need Windows. |
| Requirements | On Windows, the symbol tools (`symstore`, `pdbstr`) for file-share publishing and indexing. |
| Automatic demands | None |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `SymbolsFolder` | — | string | `$(Build.SourcesDirectory)` | — | No | Folder to search for symbol files. A UNC path does not work with the symbol store. |
| `SearchPattern` | — | multiLine | `**/bin/**/*.pdb` | — | Yes | Symbol files to publish, as glob patterns, one per line. |
| `Manifest` | — | string | — | — | No | File with more symbol client keys to publish. |
| `IndexSources` | — | boolean | `true` | `true`, `false` | No | Write source-server data into the symbol files. Windows agents only. |
| `PublishSymbols` | — | boolean | `true` | `true`, `false` | No | Publish the symbol files. With `false`, the task only indexes. |
| `SymbolServerType` | — | pickList | — | `SymbolStore`, `FileShare` | When `PublishSymbols` = `true` | Where to publish: the platform's symbol store (`SymbolStore`) or a file share (`FileShare`). |
| `SymbolsPath` | — | string | — | — | No. Shown when `PublishSymbols` = `true` and `SymbolServerType` = `FileShare`. | File share that holds the symbol store, passed to `symstore add` as `/s`. When it is empty, the files are indexed but not published. |
| `CompressSymbols` | — | boolean | `false` | `true`, `false` | No. Shown when `SymbolServerType` = `FileShare`. | Compress the symbol files on the file share. |
| `SymbolExpirationInDays` | — | string | `36530` | — | No. Shown when `PublishSymbols` = `true` and `SymbolServerType` = `SymbolStore`. | Days the symbol store keeps the symbols. |
| `IndexableFileFormats` | — | pickList | `Default` | `Default`, `Pdb`, `SourceMap`, `All` | No. Shown when `PublishSymbols` = `true` and `SymbolServerType` = `SymbolStore`. | Formats to publish. `Default` means `Pdb`. `All` means `Pdb` and `SourceMap` (`*.js.map`). |
| `DetailedLog` | — | boolean | `true` | `true`, `false` | No | Write verbose logs. |
| `TreatNotIndexedAsWarning` | — | boolean | `false` | `true`, `false` | No | Log a warning for each file whose sources could not be indexed. Otherwise this is a normal log line. |
| `UseNetCoreClientTool` | — | boolean | `false` | `true`, `false` | No | On Windows, use the upload tool that also handles DWARF and ELF files. Other agents always use it. |
| `SymbolsMaximumWaitTime` | — | string | — | — | No | Minutes to wait before the task fails. |
| `SymbolsProduct` | — | string | — | — | No | Product value for `symstore`. When it is empty, the pipeline name is used. |
| `SymbolsVersion` | — | string | — | — | No | Version value for `symstore`. When it is empty, the run number is used. |
| `SymbolsArtifactName` | — | string | `Symbols_$(BuildConfiguration)` | — | No | Name of the symbols artifact. Used only with `FileShare`. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task matches `SearchPattern` under `SymbolsFolder`. No match is a warning, not a
   failure.
3. With `IndexSources: true` on Windows, it writes the repository URL and commit into each
   file. A file it cannot index is logged, as a warning when `TreatNotIndexedAsWarning: true`.
4. With `PublishSymbols: true`:
   - `FileShare` runs `symstore add` against `SymbolsPath`, and compresses the files when
     `CompressSymbols: true`.
   - `SymbolStore` uploads the files to the platform's symbol store, with the expiry from
     `SymbolExpirationInDays`. This service is backlog, so the choice fails until it exists.
5. The task fails when publishing takes longer than `SymbolsMaximumWaitTime` minutes, or when a
   symbol tool exits with a non-zero code.

## Examples

Index sources and publish to a file share:

```yaml
steps:
  - task: SymbolsPublish@1
    inputs:
      SymbolsFolder: $(Build.BinariesDirectory)
      SearchPattern: |
        **/bin/**/*.pdb
        !**/bin/**/*.Tests.pdb
      SymbolServerType: FileShare
      SymbolsPath: \\fileserver\symbols
      CompressSymbols: true
```

## Migrating

See [task-map](../migration/task-map.md).
