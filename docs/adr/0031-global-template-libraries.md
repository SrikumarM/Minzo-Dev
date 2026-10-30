# ADR 0031: Template libraries are global, apply to chosen projects, and their files show as a tree

> Status: Accepted (2026-10-30). Implemented after v1. Supersedes in part [ADR 0027](0027-template-libraries-code-editor-and-run-back-link.md): the project of a library, its project-judged permissions and the flat file list. The user guide is [templates.md](../templates.md).

## Context

- ADR 0027 kept a template library in one project: a pipeline read only the libraries of its own project, the routes were under `/api/projects/{p}/templates`, and `templates.*` were judged in the project. A team that shares templates across projects copied them ([TD-145](../tech-debt.md#resolved)).
- Pools and agents are global objects: they belong to no project, and `pools.*` are judged on the global role.
- The Files tab listed every path on one line each, so a library with folders read as a flat list.

## Decision

**A library is global.** It belongs to no project, like a pool. Its name is unique across the server without regard to case. Each library has an applicability: every project (`allProjects`, which includes projects created later), or a list of projects (an empty list applies to none, for a library being prepared). `templates.edit` changes it with `PATCH /api/templates/{id}`.

**Applying a library is a pipeline change.** A library that applies to a project changes what that project's pipelines may run, so it is judged like editing them. Adding project X to a library, on create or with `PATCH`, needs `pipelines.edit` in X. Making a library apply to every project needs `templates.create` (on create) or `templates.edit` at All and `pipelines.edit` at All, both on the global role. Taking projects away, or turning every project off, needs only `templates.edit` on the library. A refusal is `403 forbidden` naming `pipelines.edit`.

**Reading a library.** A repository resource of `type: library` names the library as before. The server pins it only when the library applies to the pipeline's project; otherwise the compile diagnostic is "template library '`<name>`' does not apply to project '`<project>`'". Everything else of ADR 0027 is unchanged: refs, pinning to a version id, the Plan record. A `required_template` check keeps naming a library `library:<name>`; the name is global, so it means one library everywhere.

**Permissions.** `templates.view`, `templates.create`, `templates.edit` and `templates.delete` are judged on the global role, as `pools.*` are, and keep Own scope over the library's creator. Roles hold grants whatever the assignment they are used through, so the migration changes no grant: a role's `templates.*` grants now apply through a user's global role. A user who reached templates only through a project role loses them until an admin gives them a global role (docs/rbac.md). Pickers that need the libraries of one project use `GET /api/projects/{p}/templates`, judged by `pipelines.view` in that project, which lists the name, description and head of each library that applies there.

**Sync.** Git connections stay in projects, so a push or pull names a project and one of its git connections. The caller needs `connections.view` on that connection and `pipelines.edit`, both judged in that project: a push writes with the connection's token and a pull brings that project's files into a library that other projects may read, the trust of committing a pipeline's YAML there. The library remembers the connection, and through it the project.

**Migration 0022.** Every library becomes global and applies to the project it was in, with its versions, tags and sync settings. On a name clash between projects the oldest library keeps the name and each later one becomes `<name>-<project>`, cut to 100 characters; when that is taken, `<name>-<id>`, then `<name>-<id>-1`, `-2` and so on until no other library has it. A migration cannot change pipeline YAML, so the renames are kept in `template_library_renames` and the server logs one warning for each at the start that applies the migration. A row there also keeps the old name for its project: a pipeline of that project that names the old name is refused with "template library '`<old>`' was renamed to '`<new>`' for project `<project>` in the upgrade; change the YAML", even when the library that kept the name later applies to the project, and after the renamed library is deleted. So a pipeline never reads another project's library through a name it used to mean its own, and a `required_template` check that names `library:<old>` can never be met through it. The row has no foreign key, so it outlives its library.

**The Files tab is an explorer tree.** Folders come from the `/` segments of file paths: folders first, then files, each by name without regard to case, with chevrons, folder and file icons, indentation guides and the tree pattern of WAI-ARIA (`role=tree`, arrow keys, Enter, F2, Delete). New folder, Rename (of a folder: every path under it) and Delete (of a folder: every file under it) change only the working copy, as file edits did. A folder exists on the server only through its files, so a new empty folder lives in the browser until a file is saved in it. The folders a user closed are remembered per library in the browser's local storage; every other folder is open, so a new folder starts open. The icons are lucide icons, already in the bundle; no package is added.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Keep libraries in projects and add a cross-project read permission (TD-145) | Medium | A library would still have one owning project, and every reader project would need a grant on it; the request is a global object like a pool. |
| A per-project grant table with its own permission (`templates.use`) | Medium | Applicability is a property of the library that its editors set; pipelines need no permission to read templates from git either. |
| Project-judged permissions kept, checked in every project a library applies to | High | A library applying to all projects would have no project to judge in; the pools model already answers this. |
| Rewrite pipeline YAML on a rename clash | High | YAML lives in git; the server cannot commit to every repository. A log line and the upgrade note are enough for a rare clash. |
| Store empty folders on the server | Medium | A version is a map of files; a folder marker would change the version id and the git sync for no reader's benefit. |

## Consequences

- One library can serve every project, and its history, tags and pins are shared. A change at `main` reaches every project it applies to, so pinning to a tag matters more (security.md).
- Removing a project from a library makes that project's pipelines fail to compile on their next run; a redeploy reuses its stored Plan and is not affected.
- Users with only project roles no longer see the Templates screen. The Templates item moves to the global part of the sidebar, beside Pools and agents, and the old project addresses redirect.
- A push can go through a connection of any project where the caller may view connections and edit pipelines, even one the library does not apply to; the connection's token still limits what it can write.
- A user with `templates.edit` but without `pipelines.edit` in a project can edit a library that applies there, and so change what its pipelines run at `main`, but cannot make a library apply there. Pinning to a tag or version id is the guard against edits (security.md).

## Revisit when

- Teams want a library readable by some pipelines of a project but not others: add a grant table then.
- Libraries need owners other than their creator (a team), or review before a change takes effect (ADR 0027).
