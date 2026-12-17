# Template libraries

A template library keeps pipeline templates on the server, with a version history, so a team can write templates without a git repository. A library is global, like a pool: it belongs to no project, and it applies to every project or to the projects you choose. Pipelines of those projects can use it beside git template repositories. **Sync** copies a library to a git repository for backup and review, or reads it back. The design is in ADR 0027 and ADR 0031.

## Create and edit a library

Open **Templates** in the sidebar (beside Pools and agents) and choose **New template**. A name is 1 to 100 letters, digits, `.`, `_` or `-`, unique across every project without regard to case; pipelines write it in YAML. **Applies to** is the **All projects** switch, which includes projects created later, or a list of projects picked by typing. A library that applies to no project yet is fine while you prepare it. **Edit where it applies**, in the library's row menu on the Templates list, changes it later. Adding a project needs `pipelines.edit` in that project, because the library changes what its pipelines may run; **All projects** needs the template permission and `pipelines.edit` both at All on your global role. Taking a project away needs only `templates.edit`.

A library holds `.yml` and `.yaml` files in folders, such as `steps/build.yml`. The **Files** tab shows them as a tree, folders first: select a file to edit it in the code editor. The tree's buttons, and the keys below, change the working copy:

- **New file** and **New folder** create an item inside the selected folder. A folder exists only through its files, so a new folder that still holds no file is not saved.
- **Rename** (`F2`) takes a new path. Renaming a folder moves every file under it, and is refused when a file already has a new path.
- **Delete** (the `Delete` key) removes a file, or a folder with every file under it, after a confirmation.
- Up and Down move through the tree, Right opens a folder or enters it, Left closes it or goes to its folder, and Enter opens a file. The tree remembers which folders you closed, per library, in this browser; every other folder, including a new one, is open.
- A path is a file or a folder, never both, because git keeps it as one or the other: `steps.yml/build.yml` is refused while `steps.yml` is a file, and the server refuses such a save with `400`.

**Save** asks for a message and adds a version:

- Every save is a new version with a number (1, 2, 3), an id (40 hex characters), a message, an author and a time. Versions are never changed or deleted.
- **History** lists the versions. **Changes** on a version shows, line by line, what it changed against the version before it; **Restore** makes its files the newest version again, as a new version. Restore is off while you have edits that are not saved as a version.
- **Tags** name a version, such as `v1.0.0`. Moving a tag to another version changes what pipelines that pin the tag read on their next run.
- Two people saving at once: the second save is refused with "has a newer version", and nothing is lost. Reload and make the change again.

**Save draft** keeps your changes on the server without adding a version. Only you see the draft, and no pipeline reads it. The **Files** tab opens with it next time, and a warning names the files somebody else changed since. **Save** turns it into a version; **Discard edits** deletes it.

Limits: 200 files per version, 256 KB per file, 4 MB per version.

## Use a library in a pipeline

Add a repository resource of `type: library`, then refer to its files with `@alias`, as with a git template repository:

```yaml
resources:
  repositories:
    - repository: lib
      type: library
      name: ci-templates          # a library that applies to this pipeline's project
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

The run records the version id it read, so reruns use the same files even after the library changes. Pin production pipelines to a tag or a version id; `main` follows every save.

A pipeline can read a library only when the library applies to the pipeline's project; otherwise the compile says "template library '`<name>`' does not apply to project '`<project>`'". Removing a project from a library makes that project's pipelines fail on their next run.

A library has no files on disk: `checkout: lib` is an error, and so are `endpoint` and `trigger` on a library resource. The **Validate** button of the pipeline editor reads libraries as a run does.

To require a library in an environment's `required_template` check, name it `library:<name>`, for example `"repository": "library:ci-templates"`. Library names are global, so the check means the same library in every project.

## Sync with a git repository

**Sync** on a library page opens a dialog:

1. A library has no project, so choose the **Project of the connection**, then one of its git connections. The list shows the connections you can view there. Push and pull also need `pipelines.edit` in that project, because they write with its connection's token and bring its files into a library other projects may read.
2. Choose the repository (or type its path) and one of its branches. The dialog then lists the folders of that branch that hold `.yml` or `.yaml` files, at any depth, with how many each holds; **(repository root)** appears when the root holds one. For a pull, choose one of them: **Pull from git** stays off until the list has loaded and a folder is chosen, and a branch with no YAML files says "No .yml or .yaml files on this branch". It also stays off while you have edits that are not saved as a version. For a push, type a folder, for example `ci`, or pick an existing one from the suggestions; a new folder is fine, and an empty folder is the repository root.
3. **Push to git** commits the newest version into the folder as one commit by you, with the connection's token. The folder's `.yml` and `.yaml` files then match the library exactly: files the library no longer has are deleted; other files, such as a README, stay. A push to the repository root deletes nothing, because the root also holds pipeline and other YAML files. The push needs a token with write access, and a protected branch refuses it.
4. **Pull from git** reads the folder's `.yml` and `.yaml` files at the branch head and adds them as a new version when they differ from the newest one. A folder with no YAML files is refused, so a pull never empties the library.

The dialog remembers the last project, connection, repository, branch and folder. Sync never runs on its own.

## Permissions

| Permission | Allows |
|---|---|
| `templates.view` | See libraries, files, history and tags |
| `templates.create` | Create libraries |
| `templates.edit` | Save, restore, tag, change the projects a library applies to, push and pull (adding a project, push and pull also need `pipelines.edit` in that project) |
| `templates.delete` | Delete a library with its history |

These permissions are judged on your global roles, as the pool permissions are: a role in a project does not reach libraries. At Own scope you see and change only the libraries you created. Deleting a library makes the pipelines that use it fail to compile on their next run.

## Upgrade to global libraries (migration 0022)

Before migration `0022_global_template_libraries.sql`, each library belonged to one project. The migration keeps every library, with its versions, tags and sync settings, and makes it apply to that project only.

- **Names.** Names become unique across projects. When libraries of two projects share a name in any case, the oldest keeps it and each later one is renamed `<name>-<project>`, cut to 100 characters, or, when that name is taken too, `<name>-<id>`, then `<name>-<id>-1`, `-2` and so on. The server logs one warning for each rename at the start that runs the migration (`template library renamed`, with the project, the old and the new name), and the table `template_library_renames` keeps them. Change the pipelines of that project to the new name: until then they fail to compile with "template library '`<old>`' was renamed to '`<new>`' for project `<project>` in the upgrade; change the YAML". The old name stays refused in that project even when the library that kept it is later made to apply there, so a pipeline never reads the other project's library by mistake. A `required_template` check that names `library:<old name>` needs the new name too.
- **Permissions.** No role changes. A role's `templates.*` grants now apply through a user's global role only ([rbac.md](rbac.md#project-scoped-vs-global-roles)). A user who reached templates only through a role in a project loses them; give such users a global role with the template permissions.
- **Addresses and API.** The routes move from `/api/projects/{p}/templates…` to `/api/templates…` ([api/rest.md](api/rest.md#template-libraries)); `GET /api/projects/{p}/templates` stays as a read-only list of the libraries that apply to the project. Push and pull bodies name the connection's `project`. Old web addresses under `/p/{project}/templates` open the new ones.
