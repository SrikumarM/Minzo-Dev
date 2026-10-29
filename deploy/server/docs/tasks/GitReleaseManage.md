# GitReleaseManage@1

> Status: implemented after v1, in batch T3-4 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

> Works against the git host behind a `git` connection of kind `github` (GitHub and GitHub
> Enterprise Server) or `gitlab` (gitlab.com or self-managed). The agent calls the host's own
> API with the connection's token. An `ms-git-repos` connection fails the task ("a
> ms-git-repos connection has no releases"). A `generic-git` connection has no API, so the
> pipeline fails to compile when `gitConnection` names one.

## Purpose

Creates, edits or deletes a release on the git host. It can attach files as assets and add a
changelog built from commits or issues.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | A `git` connection with write access to the repository, for example one with an OAuth or personal access token. The connection must neither poll nor report status ([git-hosts.md](../git-hosts.md)); a run from a fork receives no connections, so the task fails there. |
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
| `tagPattern` | — | string | — | A regular expression | No. Shown when `tagSource` = `gitTag` | Create the release only when the commit's tag matches, for example `release-v1.*`. The expression must match the whole tag. |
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
| `changeLogCompareToReleaseTag` | — | string | — | A tag or a regular expression | When `changeLogCompareToRelease` = `lastNonDraftReleaseByTag` and `addChangeLog` = `true` | Tag of the earlier release to compare with. The expression must match the whole tag. |
| `changeLogType` | — | pickList | `commitBased` | `commitBased`, `issueBased` | When `addChangeLog` = `true` | List commits, or list the issues and pull requests in the release. |
| `changeLogLabels` | — | multiLine | `[{ "label" : "bug", "displayName" : "Bugs", "state" : "closed" }]` | A JSON array of `label`, `displayName`, `state` objects | No. Shown when `changeLogType` = `issueBased` and `addChangeLog` = `true` | Groups issues into sections by label. The first matching label wins. Empty gives one flat list. |

## Outputs

None.

## Behaviour

1. `action: create`:
   - The tag comes from `tagSource`. With `gitTag`, the agent resolves `target` to its commit
     (a branch name through the host's commits API) and pages through the repository's tags
     for the ones on that commit that `tagPattern` matches. `tagPattern` must match the whole
     tag, as in the reference task: `v1` does not match `v1.2.0`, `v1.*` does. No such tag
     means no release is created, and the task succeeds with a warning. More than one fails
     the task and names them; set `tagPattern` to pick one. With `userSpecifiedTag`, `tag` is
     required; a tag that does not exist yet is made at `target` by the host.
   - The agent creates the release at `target` with `title` (empty uses the tag), the release
     notes, `isDraft`, `isPreRelease` and `makeLatest`: on `github`
     `POST repos/<repo>/releases`, on `gitlab` `POST projects/<repo>/releases` with `tag_name`,
     `ref`, `name` and `description`.
   - A release that already exists for the tag fails the task: "a release for tag '<tag>'
     already exists; use action: edit to change it".
2. `action: edit`: the agent finds the release by `tag`. On `github`,
   `GET repos/<repo>/releases/tags/<tag>` leaves drafts out, so when it answers 404 the agent
   pages through the release list for a draft with that tag. Only the fields that are set
   change: `title`, the release notes (when the notes or the changelog give any text),
   `target`, `isDraft`, `isPreRelease` and `makeLatest` on `github` (`PATCH`); `title` and the
   notes on `gitlab` (`PUT projects/<repo>/releases/<tag>`). With nothing to change, no update
   is sent. Assets follow `assetUploadMode`. A missing release fails the task.
3. `action: delete`: the agent deletes the release with tag `tag`. The git tag itself stays.
   A missing release fails the task.
4. Release notes: `releaseNotesSource: filePath` reads `releaseNotesFilePath`, relative to
   `$(System.DefaultWorkingDirectory)`; a file that cannot be read fails the task. An empty
   `releaseNotesFilePath` gives no notes. `inline` takes `releaseNotesInline`.
5. With `addChangeLog: true`, the task builds the changelog against the release that
   `changeLogCompareToRelease` selects. It pages through the repository's releases, newest
   first, leaving out the release being made:
   - `lastFullRelease`: the newest release that is neither a draft nor a pre-release.
   - `lastNonDraftRelease`: the newest release that is not a draft.
   - `lastNonDraftReleaseByTag`: the newest non-draft release whose tag matches
     `changeLogCompareToReleaseTag`, again as a whole.

   `gitlab` has no drafts or pre-releases, so there every release counts. The commits are those
   between that release's tag and `target` (`github` `compare/<base>...<head>`, `gitlab`
   `repository/compare`). With no earlier release, the changelog lists the commits of
   `target`, and the log says so. The list stops at 250 commits, as in the reference task, and
   then ends with "The list stops at 250 commits.". On `github` a compare of more than 250
   commits keeps the oldest 250, so the newest are left out; `gitlab` keeps the newest 250
   ([TD-191](../tech-debt.md#register)). The changelog goes after the release notes, with a
   blank line between, in this format:
   - `commitBased`: a `## Changes` heading, then one line per commit, newest first:
     `- <first 7 characters of the SHA> <first line of the message>`. With no commits the list
     is the line "No commits.".
   - `issueBased`: the agent collects the `#<number>` references in the commit messages (on
     `gitlab` also `!<number>` for merge requests), fetches each issue or pull request once,
     and writes `- #<number> <title>` (`- !<number> <title>`) under `## Changes`. A reference
     with a project path in front, such as `group/project!123` in GitLab's default merge commit
     message, counts when the path is the repository's own, compared without case; a reference
     to another project is left out. When the commits reference nothing, the list is the line
     "The commits reference no issue or pull request.". With
     `changeLogLabels`, each item goes into a `### <displayName>` section of the first entry
     whose `label` it carries (labels match without case) and whose `state` it is in:
     `closed`, `open`, or empty for any (a merged merge request counts as closed). Items no
     entry takes go into `### Others`. Sections follow the order of `changeLogLabels`, then
     `Others`; empty sections are left out. An empty `changeLogLabels` gives one flat list
     without sections. A reference the host does not know (404) is left out, and the log says
     so.
6. Assets: the agent uploads each file that matches `assets` (one path or glob per line,
   relative to `$(System.DefaultWorkingDirectory)`; a line starting with `!` removes matches).
   No match gives a warning, and on `edit` nothing is removed then. An explicit empty `assets`
   uploads nothing. On `edit`, `assetUploadMode: delete` first removes every existing asset
   of the release, and `replace` removes only the assets named like an uploaded file.
   - `github`: each file goes to the release's upload URL with its name. GitHub renames a file
     on upload, turning each run of characters other than letters, digits, `.`, `-` and `_`
     into `.`, so `replace` compares names after the same change: `my file.zip` replaces
     `my.file.zip`. When GitHub still answers that the name exists, `replace` removes the asset
     the release lists under that name and uploads the file again.
   - `gitlab` keeps files in its package registry. Each file goes to the project's generic
     package `release-assets`, with the tag as the package version, at
     `PUT projects/<repo>/packages/generic/release-assets/<tag>/<file name>`; then the release
     gets a link of type `other`, named after the file, to that package file's API URL.
     Characters a package path does not take (anything but letters, digits, `.`, `_`, `+` and
     `-`) become `-` in the tag and file name, so tag `release/v1` uses version `release-v1`.
     Removing an asset removes the release link; the package file stays.
7. `gitlab` releases have no draft, pre-release or latest flag. On `create` and `edit` there,
   `isDraft: true`, `isPreRelease: true` or a `makeLatest` other than `true` each give a
   warning naming the ignored input, and the task goes on.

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
