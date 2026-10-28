# Template libraries

A template library keeps pipeline templates on the server, with a version history, so a team can write templates without a git repository. Pipelines can use a library and git template repositories side by side. **Sync** copies a library to a git repository for backup and review, or reads it back. The design is in [ADR 0027](adr/0027-template-libraries-code-editor-and-run-back-link.md).

## Create and edit a library

Open **Templates** in the sidebar (under Delivery) and choose **New library**. A name is 1 to 100 letters, digits, `.`, `_` or `-`; pipelines write it in YAML.

A library holds `.yml` and `.yaml` files in folders, such as `steps/build.yml`. Open a file to edit it in the code editor; **New file** adds one, and the file menu renames or deletes it. **Save** asks for a message and adds a version:

- Every save is a new version with a number (1, 2, 3), an id (40 hex characters), a message, an author and a time. Versions are never changed or deleted.
- **History** lists the versions. Select one to see its files and its changes against the version before it; **Restore** makes its files the newest version again, as a new version.
- **Tags** name a version, such as `v1.0.0`. Moving a tag to another version changes what pipelines that pin the tag read on their next run.
- Two people saving at once: the second save is refused with "has a newer version", and nothing is lost. Reload and make the change again.

Limits: 200 files per version, 256 KB per file, 4 MB per version.

## Use a library in a pipeline

Add a repository resource of `type: library`, then refer to its files with `@alias`, as with a git template repository:

```yaml
resources:
  repositories:
    - repository: lib
      type: library
      name: ci-templates          # the library, in this pipeline's project
      ref: refs/tags/v1.0.0       # optional: default is main, the newest version

    - repository: templates       # a git template repository still works
      type: git
      name: Templates/Templates
      ref: refs/heads/master

stages:
  - stage: Build
    jobs:
      - job: Build
        steps:
          - template: steps/build.yml@lib
            parameters:
              nodeVersion: 20
```

`ref` takes:

| `ref` | Reads |
|---|---|
| `main`, `latest` or `refs/heads/main` (default) | The newest version when the run starts |
| `refs/tags/v1.0.0`, or `v1.0.0` | The version the tag names |
| A version id (40 hex characters) | Exactly that version |

The run records the version id it read, so reruns and redeploys use the same files even after the library changes. Pin production pipelines to a tag or a version id; `main` follows every save.

A library has no files on disk: `checkout: lib` is an error, and so are `endpoint` and `trigger` on a library resource. The **Validate** button of the pipeline editor reads libraries as a run does.

To require a library in an environment's `required_template` check, name it `library:<name>`, for example `"repository": "library:ci-templates"`.

## Sync with a git repository

**Sync** on a library page opens a dialog:

1. Choose one of the project's git connections. The list shows the connections you can view.
2. Choose the repository (or type its path), the branch and a folder, for example `ci`. Leave the folder empty for the repository root.
3. **Push to git** commits the newest version into the folder as one commit by you, with the connection's token. The folder's `.yml` and `.yaml` files then match the library exactly: files the library no longer has are deleted; other files, such as a README, stay. A push to the repository root deletes nothing, because the root also holds pipeline and other YAML files. The push needs a token with write access, and a protected branch refuses it.
4. **Pull from git** reads the folder's `.yml` and `.yaml` files at the branch head and adds them as a new version when they differ from the newest one.

The dialog remembers the last connection, repository, branch and folder. Sync never runs on its own.

## Permissions

| Permission | Allows |
|---|---|
| `templates.view` | See libraries, files, history and tags |
| `templates.create` | Create libraries |
| `templates.edit` | Save, restore, tag, push and pull |
| `templates.delete` | Delete a library with its history |

Every role gets `templates.view` where it has `pipelines.view`, and the other three where it has `pipelines.edit`. Deleting a library makes the pipelines that use it fail to compile on their next run.
