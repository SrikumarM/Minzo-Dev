# ADR 0053: ContainerImage@1 is now Container@1, and the old name is an alias

> Status: Accepted 2026-11-17.

`ContainerImage@1` does more than images: it builds and pushes images, logs in to and out of a
registry, and starts and stops containers. The user asked for the more general name
`Container@1`.

**Rename.** The catalogue entry, the manifest (`manifests/Container.yaml`), the task page
(`docs/tasks/Container.md`), the agent runner, the examples and the migration map use
`Container@1`. The inputs, outputs, demands and behaviour do not change.

**Alias, not removal.** Unlike the tasks of [ADR 0042](0042-one-task-per-function.md), which fail
to compile, a renamed task keeps working. `renamed` in `internal/server/tasks/catalog.go` maps
`ContainerImage` to `Container`: `Resolve` looks the new name up when the old one is not in the
catalogue, in any case. The compiler records the canonical name in the plan and adds a warning at
the step, "`ContainerImage@1 is now Container@1`". The old name is no task of its own
(`HasName` is false for it), and a step that names it resolves to the built-in task before any
plugin.

**Agents.** The server sends the plan's task name, which is `Container` for every pipeline
compiled after this change. A plan compiled before it, such as a queued or re-run job, still says
`ContainerImage`. The agent keeps a runner under both names, so a new agent runs either. An agent
built before this change knows only `ContainerImage@1` and fails a `Container@1` step as an
unknown task; built-in tasks have no minimum agent version, so update the agents with the server.
