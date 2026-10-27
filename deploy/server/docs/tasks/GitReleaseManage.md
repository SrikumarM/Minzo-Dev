# GitReleaseManage@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog, with no date set.

> Works against the git host behind a `git` connection: GitHub, GitLab, or another host
> through its adapter. The adapter turns each call into the host's own API.

## Purpose

Creates, edits or deletes a release on the git host. It can attach files as assets and add a
changelog built from commits or issues.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | A `git` connection with write access to the repository, for example one with an OAuth or personal access token. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `gitConnection` | — | connection:git | — | A `git` connection | Yes | Connection to the git host. |
| `repositoryName` | — | string | `$(Build.Repository.Name)` | `<owner>/<repo>` path on the host | Yes | Repository that owns the release. |
| `action` | — | pickList | `create` | `create`, `edit`, `delete` | Yes | What to do with the release. |
| `target` | — | string | `$(Build.SourceVersion)` | A commit SHA or branch name | When `action` = `create` or `edit` | Commit the release points at. |
| `tagSource` | — | pickList | `gitTag` | `gitTag`, `userSpecifiedTag` | When `action` = `create` | `gitTag`: use the tag already on the `target` commit. `userSpecifiedTag`: use `tag`. |
| `tagPattern` | — | string | — | A regular expression | No. Shown when `tagSource` = `gitTag` | Create the release only when the commit's tag matches, for example `release-v1.*`. |
| `tag` | — | string | — | — | When `action` = `edit` or `delete`, or `tagSource` = `userSpecifiedTag` | Tag that names the release. |
| `title` | — | string | — | — | No. Shown when `action` = `create` or `edit` | Release title. Empty uses the tag. |
| `releaseNotesSource` | — | pickList | `filePath` | `filePath`, `inline` | No. Shown when `action` = `create` or `edit` | Take the release notes from a file or from `releaseNotesInline`. |
| `releaseNotesFilePath` | — | filePath | — | — | No. Shown when `releaseNotesSource` = `filePath` | File with the release notes. |
| `releaseNotesInline` | — | multiLine | — | Markdown | No. Shown when `releaseNotesSource` = `inline` | Release notes text. |
| `assets` | — | multiLine | `$(Build.ArtifactStagingDirectory)/*` | Paths or globs, one per line | No. Shown when `action` = `create` or `edit` | Files to attach to the release. |
| `assetUploadMode` | — | pickList | `delete` | `delete`, `replace` | No. Shown when `action` = `edit` | `delete`: remove all existing assets, then upload. `replace`: replace only assets with the same name. |
| `isDraft` | — | boolean | `false` | `true`, `false` | No. Shown when `action` = `create` or `edit` | Keep the release unpublished as a draft. |
| `isPreRelease` | — | boolean | `false` | `true`, `false` | No. Shown when `action` = `create` or `edit` | Mark the release as a pre-release. |
| `makeLatest` | — | pickList | `true` | `true`, `false`, `legacy` | No. Shown when `action` = `create` or `edit` | Whether this release becomes the repository's latest. `legacy` leaves the choice to the host's own rule, based on date and version. |
| `addChangeLog` | — | boolean | `true` | `true`, `false` | No. Shown when `action` = `create` or `edit` | Append a list of changes since an earlier release to the release notes. |
| `changeLogCompareToRelease` | — | pickList | `lastFullRelease` | `lastFullRelease`, `lastNonDraftRelease`, `lastNonDraftReleaseByTag` | When `addChangeLog` = `true` | Earlier release the changelog starts from. |
| `changeLogCompareToReleaseTag` | — | string | — | A tag or a regular expression | When `changeLogCompareToRelease` = `lastNonDraftReleaseByTag` and `addChangeLog` = `true` | Tag of the earlier release to compare with. |
| `changeLogType` | — | pickList | `commitBased` | `commitBased`, `issueBased` | When `addChangeLog` = `true` | List commits, or list the issues and pull requests in the release. |
| `changeLogLabels` | — | multiLine | `[{ "label" : "bug", "displayName" : "Bugs", "state" : "closed" }]` | A JSON array of `label`, `displayName`, `state` objects | No. Shown when `changeLogType` = `issueBased` and `addChangeLog` = `true` | Groups issues into sections by label. The first matching label wins. Empty gives one flat list. |

## Outputs

None.

## Behaviour

1. `action: create`:
   - The tag comes from `tagSource`. With `gitTag`, a `target` commit without a matching tag
     means no release is created, and the task succeeds with a warning.
   - The adapter creates the release at `target` with `title`, the release notes, `isDraft`,
     `isPreRelease` and `makeLatest`.
2. `action: edit`: the adapter finds the release by `tag` and updates the fields that are set.
   Assets follow `assetUploadMode`.
3. `action: delete`: the adapter deletes the release with tag `tag`. The git tag itself stays.
4. With `addChangeLog: true`, the task builds the changelog against the release that
   `changeLogCompareToRelease` selects:
   - `lastFullRelease`: the newest release that is neither a draft nor a pre-release.
   - `lastNonDraftRelease`: the newest release that is not a draft.
   - `lastNonDraftReleaseByTag`: the newest non-draft release whose tag matches
     `changeLogCompareToReleaseTag`.
5. The agent uploads each file that matches `assets`.
6. A host without drafts, pre-releases or a "latest" flag ignores those inputs. Whether the
   task warns then: TBD.

## Examples

Create a release from a tagged commit, with assets:

```yaml
steps:
  - task: GitReleaseManage@1
    condition: startsWith(variables['Build.SourceBranch'], 'refs/tags/release-v')
    inputs:
      gitConnection: git-host
      repositoryName: acme/cli-tools
      tagPattern: release-v.*
      assets: |
        $(Build.ArtifactStagingDirectory)/*.zip
        $(Build.ArtifactStagingDirectory)/CHANGES.md
```

Publish a draft release:

```yaml
steps:
  - task: GitReleaseManage@1
    inputs:
      gitConnection: git-host
      action: edit
      tag: $(DraftTag)
      isDraft: false
      addChangeLog: false
```

## Migrating

See [task-map](../migration/task-map.md).
