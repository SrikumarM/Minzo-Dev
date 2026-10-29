# ReleaseAssetDownload@1

> Status: implemented after v1, in batch T3-4 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

> Works against the git host behind a `git` connection of kind `github` (GitHub and GitHub
> Enterprise Server) or `gitlab` (gitlab.com or self-managed). The agent calls the host's own
> API with the connection's token.

## Purpose

Downloads the assets attached to a release on the git host, such as installers or binaries
that another repository publishes.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Requirements | A `git` connection with read access to the repository. The connection must neither poll nor report status ([git-hosts.md](../git-hosts.md)); a run from a fork receives no connections, so the task fails there. |
| Automatic demands | None. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Aliases column means none. `—` in the Default column means no default. `—` in the
Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `connection` | — | connection:git | — | A `git` connection | Yes | Connection to the git host. |
| `userRepository` | — | string | — | `<owner>/<repo>` path on the host | Yes | Repository that holds the releases. |
| `defaultVersionType` | — | pickList | `latest` | `latest`, `specificVersion`, `specificTag` | Yes | `latest`: the newest release. `specificVersion`: the release named in `version`. `specificTag`: the release whose tag is `version`. |
| `version` | — | string | — | — | When `defaultVersionType` != `latest` | Release to download: its id (GitHub, all digits) or name for `specificVersion`, its tag for `specificTag`. |
| `itemPattern` | — | multiLine | `**` | minimatch patterns, one per line | No | Assets to download, matched against the asset name. `**` takes all of them. |
| `downloadPath` | — | filePath | `$(System.ArtifactsDirectory)` | — | Yes | Folder on the agent that receives the assets. |

## Outputs

None. The task cannot set variables.

## Behaviour

1. The agent finds one release of `userRepository` through the host's API:
   - `latest`: the newest release that is neither a draft nor a prerelease
     (`releases/latest` on GitHub, `releases/permalink/latest` on GitLab).
   - `specificTag`: the release of tag `version`.
   - `specificVersion`: on GitHub, a `version` of digits only is the release id; any other
     `version` is the release name. GitLab's API has no release id, so there `version` is
     always the name. A name is looked up in the newest 1000 releases, 100 a page
     ([TD-189](../tech-debt.md#register)).
2. It keeps the assets whose name `itemPattern` matches. The lines work as in
   `ArtifactDownload@1`: `**` for any folders, `*` and `?` within a name, and a line that
   starts with `!` keeps every name its pattern does not match. An asset is kept when any line
   keeps it, so `!*.sha256` alone takes every asset but the checksums. The assets are GitHub's
   uploaded files, and GitLab's release links, fetched at the link's `url`; GitLab's generated
   source archives are not assets.
3. Each kept asset is written to `downloadPath/<name>`, through a temporary file renamed when
   it is complete, and logged with its size. The folder is made when missing; an existing file
   of the same name is replaced. A kept asset whose name holds a path separator, or is `.` or
   `..`, fails the task before anything is downloaded.
4. The connection's token goes only to a URL with the connection's scheme and host. On GitLab
   it goes only to a link whose path is under the repository's project in the API
   (`/api/v4/projects/<URL-escaped repository path>/`) or in its web pages
   (`/<repository path>/-/`), with the repository path compared without case. Every other link
   gets no token: a link to another host, to another project or page of the same host, or one
   that names the project by its numeric id. Such a link is fetched only over https; an
   `http` link fails the task and names the asset. A redirect that changes the scheme or
   leaves the host, such as GitHub's storage, drops the token, and the log names the host the
   file came from. A host that answers with its sign-in page, as GitLab does for a private
   project's link fetched without a token, fails the task: "the host answered with its sign-in
   page: the connection cannot read this asset".
5. No kept asset: the step succeeds with a warning.
6. The task fails when the repository or release does not exist or the token cannot see it
   (404), or the connection may not read it (401 or 403). An `ms-git-repos` connection fails
   with "a ms-git-repos connection has no releases". A `generic-git` connection has no host
   API, so the pipeline fails to compile when `connection` names one.

`downloadPath` defaults to `System.ArtifactsDirectory`, the job's staging folder
([variables.md](../variables.md)). A relative path is under `System.DefaultWorkingDirectory`.

## Examples

```yaml
steps:
  - task: ReleaseAssetDownload@1
    inputs:
      connection: git-host
      userRepository: acme/cli-tools
      defaultVersionType: specificTag
      version: v3.2.0
      itemPattern: '*linux-amd64*'
      downloadPath: $(Pipeline.Workspace)/tools
```

## Migrating

See [task-map](../migration/task-map.md).
