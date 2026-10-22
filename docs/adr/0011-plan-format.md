# ADR 0011: The Plan is versioned JSON with every default written out

> Status: implemented in milestone M3 (`internal/pipeline/plan`, `internal/server/compiler`).

This record explains the shape of the Plan: the compiled form of a pipeline that the server
stores per run and that the scheduler, the agent and the redeploy rewrite read. It is for anyone
working on the compiler, the scheduler, the agent executor or redeploy. The pipeline grammar is in
[yaml-reference.md](../yaml-reference.md); the stored examples are in
`internal/server/compiler/testdata/golden/`.

**Status:** Accepted (2026-10-21)

## Context

- The compiler expands templates, evaluates `${{ }}` and normalizes shorthands once per run
  ([ADR 0008](0008-shorthands-compile-to-tasks.md)). Everything after it works from its output.
- The scheduler, the agent and the redeploy rewrite ([ADR 0005](0005-redeploy-guard-plan-rewrite.md))
  are written in later milestones. If each of them re-applies YAML defaults, their rules drift
  from the compiler's.
- A redeploy reuses the stored Plan of a historic run. It must find every step that reads the
  current run's artifacts and every template file that shaped the run.
- Stored Plans outlive the code that wrote them, so a reader must know which format it holds.
- The same input must give the same bytes, so stored Plans can be compared and reviewed.

## Decision

The Plan is UTF-8 JSON with `"planVersion": 1`. The encoder writes struct fields in a fixed order,
sorts map keys, indents with two spaces and does not escape HTML characters.

**Top level**

| Field | Content |
|---|---|
| `planVersion` | `1`. A reader rejects a version it does not know. |
| `name`, `appendCommitMessageToRunName`, `lockBehavior` | Run name format and pipeline lock behaviour; `lockBehavior` defaults to `sequential`. |
| `parameters` | `{name, type, value}` for every root parameter, with the run value or the default, typed. |
| `resources` | `self {ref, sha}`; `repositories [{alias, name, type, endpoint, ref, sha}]` pinned before expansion; `pipelines [{alias, source, project, version, branch, tags}]`. |
| `variables` | Root variable entries in declared order (see below). |
| `templatesUsed` | `{alias, path, sha, extends}` for every template file read, in first-read order. |
| `stages` | Stages in file order. |

**Stages and jobs**

- A stage has `name`, `displayName`, `dependsOn`, `condition`, `lockBehavior`, `trigger`
  (`automatic` or `manual`), `isSkippable`, `templateContext`, `variables` and `jobs`.
- A job has `name`, `kind` (`job` or `deployment`), `displayName`, `dependsOn`, `condition`,
  `continueOnError`, `timeoutInMinutes`, `cancelTimeoutInMinutes`, `pool {name, demands, server}`,
  `variables`, `workspace {clean}`, `templateContext`, and either `steps` or a deployment.
- A job `strategy` holds `matrix [{name, variables}]` and `maxParallel`, or `parallel`.
- A deployment job has `environment {name, resourceName, resourceId, resourceType, tags}` and
  `deployment {strategy, maxParallel, hooks}`. `strategy` is `runOnce` or `rolling`. `hooks` is
  keyed `preDeploy`, `deploy`, `routeTraffic`, `postRouteTraffic`, `onFailure` and `onSuccess`;
  each hook has `steps` and, on `deploy`, `autoDownload`. A hook has no pool: all hooks of a
  target run on that target's agent.

**Steps**

- Every step has `kind`, `name`, `displayName`, `condition`, `continueOnError`, `enabled`,
  `timeoutInMinutes`, `retryCountOnTaskFailure` and `env`.
- `kind: task` adds `task` (the catalogue name), `major`, `version` (the manifest version) and
  `inputs`. Input names are the manifest names, with aliases resolved. Values are strings.
  Task defaults are not filled in.
- `kind: checkout` adds `repository` (`self` or an alias) and `checkout`, the other options as
  strings. `checkout: none` writes no step and turns off the implicit checkout.
- Shorthands appear only as tasks ([ADR 0008](0008-shorthands-compile-to-tasks.md)).

**Variables.** An entry is `{name, value, readonly, runtime}` or `{group}`. `runtime: true` marks a
`$[ ]` value. Consumers trust the flag and never look for `$[` again. `$$[` is already reduced to
`$[` with `runtime` false. `$(...)` macros, including `$$(`, are kept as written for the agent.

**Defaults are written out.** A reader never applies a YAML default:

- `condition` is `succeeded()` on stages, jobs and steps when the file sets none.
- A stage with no `dependsOn` depends on the stage before it; `dependsOn: []` stays empty.
- A job has `timeoutInMinutes` 60 and `cancelTimeoutInMinutes` 5 unless set.
- The implicit stage and job of a `jobs` or `steps` pipeline are named `__default`.
- A job on an agent pool with no `checkout` step gets `checkout: self` first. `pool: server`
  jobs and deployment jobs get none.
- Rolling `maxParallel` defaults to `"1"`. A matrix with no `maxParallel` gets the leg count.
- A step with no `displayName` gets one: the script's first line (60 characters at most),
  `Publish <artifact>`, `Download <artifact>` or `Download all artifacts`,
  `Checkout <repository>`, or the task reference as written.

**Names are in their declared case.** `dependsOn` entries take the case of the stage or job they
name, `task` takes the catalogue name, and input names take the manifest name. Consumers compare
Plan names exactly.

**Redeploy fields.**

- On `ArtifactDownload@1` and `BuildArtifactDownload@1`, a missing `buildType` is written as
  `current`. The redeploy rewrite therefore finds every download that reads the current run by
  one input value.
- `resources.repositories` and `templatesUsed` record the pinned SHA of every repository and
  template file. A redeploy can show, and later re-check, exactly what shaped the run.

**Positions stay out of the Plan.** A value substituted from a template keeps the file, line and
column of the literal it came from, and a computed value takes those of its expression. That origin
is used for diagnostics during the compile only. The Plan holds no positions, so moving a line in
a template does not change the Plan.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Store the expanded YAML | Low | Every reader would re-apply shorthands, defaults and name case. The rules would drift between compiler, scheduler, agent and redeploy. |
| Store the Plan with defaults left implicit | Low | Smaller, but each reader repeats the default rules, and a later default change would silently alter old runs. |
| A binary format (protobuf, CBOR) | Medium | Needs a schema toolchain and is unreadable in reviews, logs and the expected-Plan tests. Plans are small enough for JSON. |
| Keep source positions in the Plan | Low | Moving a template line would change every Plan that uses it, and positions are only needed for compile diagnostics. |
| Fill task input defaults into the Plan | Medium | Ties the stored Plan to one manifest version, so a task fix to a default would not reach redeploys. Only `buildType` is filled, because redeploy depends on it. |

## Consequences

**Positive**

- The scheduler, agent and redeploy rewrite read one explicit shape and apply no YAML rules.
- The expected-Plan tests compare bytes. A change in compiler behaviour shows up as a reviewed
  diff in `testdata/golden/`.
- Old runs keep their meaning when a default changes later, because the default was written out.

**Negative**

- Plans are larger than the YAML they come from: every step repeats its defaults.
- Any field change needs a new `planVersion` or a backward-compatible addition, and readers must
  handle every version still stored.
- A default changed in the docs must also change in the compiler, and the expected Plans must be
  regenerated and reviewed.

## Revisit when

- Stored Plans grow past a few megabytes, or storing them becomes a cost.
- A consumer needs data the compiler drops, such as source positions for runtime errors.
- A second Plan version is needed: then define how readers handle each stored version.
