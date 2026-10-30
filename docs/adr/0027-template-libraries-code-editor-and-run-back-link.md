# ADR 0027: Templates live in versioned in-app libraries as well as in git, pipeline YAML is edited in a code editor, and the run page links back

> Status: Accepted. Builds on the template rules in [yaml-reference.md](../yaml-reference.md) (templates from pinned repository resources), [ADR 0018](0018-environment-checks-approvals-and-locks.md) (the `required_template` check), [ADR 0022](0022-roles-own-scope-robots-audit-chain-and-guide.md) (roles and Own scope) and [ADR 0024](0024-web-ui-vite-tailwind-lucide-bundled-font-and-build-only-licences.md) (web dependencies and the licence lint). It amends the rule that every template file comes from a git repository.

This record answers three requests: a **Templates** menu whose templates pipelines can use next to templates from git, with version history kept by the server and a **Sync** to a git repository for backup; a pipeline YAML editor that works like a code editor; and a back link on the run page. The user guide is [templates.md](../templates.md).

**Status:** Accepted (2026-10-28). Superseded in part by [ADR 0031](0031-global-template-libraries.md) (2026-10-30): libraries are global and apply to chosen projects, `templates.*` are judged on the global role, sync names the connection's project, and the Files tab is a tree. The rest of this record stands.

## Context

- A template is read only through a `resources.repositories` entry: the server pins its `ref` to a commit on a mirror and every read uses that commit, so a run and its redeploys use the same file (`templates_used`, `required_template`).
- Teams migrating from another CI product keep templates written for an older deployment model in their git host and need new ones without touching the old repository. Some have no write access to a template repository at all.
- The pipeline YAML editor of M14 is a plain text area: no highlighting, no inline errors, no formatting.
- The run page (`/runs/{id}`) is a global route and has no way back to its pipeline except the sidebar.

## Decision

**Template libraries.** A project holds any number of named template libraries. A library is a set of files (path to text) with a linear history of versions, each a full snapshot. A version has a number (1, 2, 3 per library), an id (40 lowercase hex: SHA-256 over the parent id and the sorted files, cut to 160 bits), a message, an author and a time. Tags name versions (`v1.0.0`). Saving a change, restoring an old version and pulling from git each add a version on top of the head the caller read; a save on an older head is `409 conflict`. Nothing rewrites or deletes a version; deleting the library deletes all of it.

**Using a library.** A repository resource of `type: library` names a library of the pipeline's project:

```yaml
resources:
  repositories:
    - repository: lib
      type: library
      name: ci-templates
      ref: refs/tags/v1.0.0   # default refs/heads/main: the newest version
```

Its `ref` is `main`, `latest` or `refs/heads/main` for the head, a tag (`refs/tags/<tag>` or the bare tag name), or a version id. The server pins it to a version id as it pins a git ref to a SHA, and every `@lib` read uses that version, so a run, its reruns and redeploys use the same files and the Plan records `type: library` with the ref and the version id. `endpoint` and `trigger` are refused on a library resource, and `checkout: lib` is a diagnostic: a library has no git history to check out. Git repository resources keep working unchanged, so a pipeline can use both.

**`required_template` and libraries.** A check names a library as `repository: library:<name>`. A library resource never matches a plain repository name, so creating a library that shares a git repository's name cannot pass a check meant for that repository.

**Sync.** Sync uses one of the project's git connections, a repository, a branch and a folder (default the root), remembered on the library. **Push** commits the head version to the branch as one commit by the caller, through the connection's token, with a fast-forward push (as the YAML editor does): the folder then holds exactly the library's files. **Pull** reads every `.yml` and `.yaml` file under the folder at the branch head and adds a version when they differ from the head. Sync is a manual action; nothing runs on a schedule.

**Permissions.** `templates.view`, `templates.create`, `templates.edit` (save, restore, tags, sync) and `templates.delete`, project-judged, with Own scope over the library's creator. The migration grants `templates.view` to every role at its `pipelines.view` scope and the other three at its `pipelines.edit` scope.

**Code editor.** The pipeline YAML editor and the template file editor use CodeMirror 6 with its YAML language: highlighting, line numbers, folding, bracket matching, search and replace, multiple cursors, undo history, comment toggling and indentation. Lint marks come from two sources: the client parses the text with the `yaml` package as you type, and **Validate** places the server's compile diagnostics (`file:line:col`) on their lines. **Format** (`Shift+Alt+F`) re-prints the document with the `yaml` package at two-space indentation, keeping comments and `${{ }}` expressions; one undo reverts it. `Ctrl+S` opens the save dialog. The editor lives in an open shadow root: there CodeMirror styles itself with constructed style sheets instead of a `<style>` element, so the Content-Security-Policy keeps `style-src 'self'`. All new packages are MIT or ISC and ship in the bundle, so `NOTICE` names them.

**Run page back link.** The run page header starts with a back arrow to its pipeline's page, as the YAML editor's does.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Templates only in git (no in-app store) | Low | The request is explicitly an in-app store; teams without write access to a template repository could not keep templates at all. |
| A git server inside ci-server for libraries | High | A bare repository per library, a git HTTP endpoint, credentials and garbage collection, for history the database already keeps. |
| Store only diffs between versions | Medium | Template sets are kilobytes; full snapshots make read, restore and pin one row each. |
| Branches in libraries | Medium | Tags plus a linear head cover pinning; branches add merge, which the request does not need. |
| Global libraries shared by every project | Medium | Connections and roles are per project; a cross-project read would need its own permission (TD-145). |
| Two-way automatic sync | High | Conflicts between the server's head and the branch need a merge policy; manual push and pull keep each action explicit. |
| Monaco (the VS Code editor) | High | Several megabytes, web workers and a YAML language server; CodeMirror 6 gives the same editing features in a fraction of the size, and its styles work under the existing Content-Security-Policy. |
| Format on the server | Medium | Go's YAML printer loses comments and layout; the browser's `yaml` package keeps them. |

## Consequences

- A run's templates can come from the database. A library version is never deleted while its library exists, so a pinned version stays readable; deleting a library makes the redeploy of a run that used it fail to compile only if it compiles again (redeploy reuses the stored Plan, so it does not).
- `templates.edit` holders can push to any branch the chosen connection's token may write, as `pipelines.edit` holders can with the YAML editor (security.md).
- The web bundle grows by the CodeMirror packages and `yaml`, all MIT or ISC: the one script is about 1.07 MB before compression.
- Browser tests put text into the editor by pasting it: a native multi-line insert into the editable DOM makes the browser write style attributes, which the policy refuses and the flows count as errors.
- Library versions are kept forever (TD-146).

## Revisit when

- Teams want one library across projects (TD-145).
- Libraries grow past a few hundred versions or a few megabytes per version (TD-146).
- Teams need review before a library change takes effect: add a draft state or pull-request style approval.
