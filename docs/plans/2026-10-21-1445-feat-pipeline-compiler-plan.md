---
title: Pipeline Compiler - Plan
type: feat
date: 2026-10-21
topic: pipeline-compiler
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
---

# Pipeline Compiler - Plan

## Goal Capsule

- **Objective:** A pipeline author's `pipeline.yml` and its templates compile into the same Plan every time, and every mistake is reported at its file, line and column, so the server, agent and redeploy milestones can be built on a Plan that already works.
- **Means:** Roadmap milestones M1 to M3 in Go, one commit per milestone, with the Plan format fixed in ADR 0011 (KTD9).
- **Product authority:** This plan covers roadmap milestones M1 to M3 only (`docs/roadmap.md`). The server, agent, deployments, task code, web UI and end-to-end harness are later plans and not active scope.
- **Execution profile:** Build and test only inside the local `golang:1.27` Docker image (KTD3). Three commits on `main`: U1–U2 (M1), U3–U4 (M2), U5–U9 (M3). No push.
- **Stop conditions:** Stop and report if the YAML dependency cannot be fetched, if an example cannot compile without changing a documented rule that KTD13 does not cover, or if a settled decision proves unworkable.
- **Open blockers:** None.

---

## Product Contract

Product Contract preservation: restructured, no scope change. R10 clarified: the compile context covers every compile-time predefined variable, and pins come from a resolver the compiler calls, because a repository `ref` can depend on a runtime parameter. R16 clarified: every diagnostic carries a severity, because R18 already requires a warning. R19 widened to match the existing Key Decision on TBD defaults. AE4 rewritten onto a test fixture, because no example has that case.

### Summary

Build the Go project base and the pipeline compiler as roadmap milestones M1 to M3. The compiler loads a pipeline and its templates, evaluates compile-time expressions, expands templates, rewrites shorthand steps into tasks, and outputs a Plan. Every pipeline under `examples/` compiles to a reviewed, stored expected Plan, and broken inputs produce the expected errors.

### Problem Frame

The project is a complete design with no code. The design was written first so every part agrees before anything is built, and the user has now approved building the whole application.

Every later part depends on the compiled Plan. The server stores it on each run, the scheduler walks its stages and jobs, the agent runs its steps, and redeploy rewrites it. None of that can start, or be tested, until a pipeline file compiles into a Plan the same way every time.

Pipeline authors will hit the compiler first and most often. A rejected file with a vague error costs them a push-and-wait cycle on a shared server, so errors must name the exact place and, for a typo, the likely intended word.

### Key Decisions

- **Roadmap order, compiler first.** The compiler is planned before the server and agent because every later part reads its Plan and it needs no database. (session-settled: user-approved — chosen over a thin end-to-end slice, deploy path first, or one requirements doc for all of v1: it unblocks every later part with the least added scope.)
- **The platform's own pipeline language and vendor-neutral names.** (session-settled: user-directed — chosen over running each host's native CI files and over third-party names: the project is to be published under Apache-2.0.) Governs R4, R18.
- **Container jobs, the plugin SDK, `ci-migrate`, and T2 and T3 tasks wait for post-v1.** (session-settled: user-directed — chosen over building them in v1: the v1 need is build plus rolling deploys with approvals and redeploy.) Governs R13, R18.
- **The compiler defines the Plan's shape.** The docs name the Plan but never define its fields, and the server, agent and redeploy all read it, so this work fixes the shape and records it as an ADR. Governs R14.
- **Open choices in the docs get a default, not a stop.** Where the docs leave a compiler choice open (TBD), this work picks a default and writes it into the owning doc. Governs R19.
- **Checks that need the server wait for M6.** Pinning repository references to real commits and checking that an agent pool exists need server state, so the compiler asks a resolver supplied by its caller, and tests supply a fake. Governs R9, R10.

### Requirements

**Project base (M1)**

- R1. The repository builds and tests with one command each, run inside the local `golang:1.27` container, because Go is not installed on the host.
- R2. A cross-build produces the agent binary for Linux and Windows.
- R3. Every source file carries an Apache-2.0 SPDX header, and a test fails the build when a source file lacks one.
- R4. A test fails the build when a banned third-party CI name appears anywhere outside the allowed files listed in `docs/TRADEMARKS.md`.
- R5. A compose file describes PostgreSQL 16, S3-compatible storage and the server for later milestones; this plan only writes it.

**Expressions (M2)**

- R6. Every function, literal type and type-conversion rule in `docs/expressions.md` behaves as documented, in both compile-time and runtime evaluation.
- R7. Status functions are answered by an interface that the scheduler will implement later; the compiler rejects them in compile-time expressions.
- R8. A `$(name)` macro is replaced when `name` is a known variable and left exactly as written otherwise.

**Compiling a pipeline (M3)**

- R9. The compiler reads the pipeline file and its templates through a source it is given: a local folder in tests, the git mirror later.
- R10. Compiling takes the trigger context as input (every predefined variable that `docs/variables.md` marks available at compile time, plus runtime parameter values), and asks a resolver supplied by the caller to pin each repository `ref` to a commit and to confirm that a pool exists.
- R11. The compiler expands `template`, `extends`, `@alias` and `@self`, typed template parameters, and `${{ if / elseif / else / each / insert }}` in the order `docs/yaml-reference.md` gives.
- R12. Shorthand steps become tasks as `docs/adr/0008-shorthands-compile-to-tasks.md` defines, so a Plan holds only `checkout` and `task` steps.
- R13. Task references are checked against the full catalogue in `docs/tasks/README.md`. A T1 task with valid inputs is accepted, a task from a later tier is rejected with "task not implemented yet", and an unknown task is rejected with a did-you-mean suggestion. This work adds the T1 task definitions (name, version, inputs), not the task code.
- R14. A successful compile outputs a Plan that records stages, jobs and steps after expansion, variables by scope, the runtime expressions left for the server, runtime parameter values, pinned repository commits, and the templates used (`alias`, `path`, `sha`).
- R15. The same inputs always produce a byte-identical Plan.
- R16. Every diagnostic reports severity, file, line, column and a message. A file from a repository resource is named `path@alias`. The compiler reports all errors it can find in one pass, not only the first.
- R17. The compiler enforces the limits in `docs/yaml-reference.md`, and exceeding one is an error.
- R18. Unknown keys are rejected with a did-you-mean suggestion. Unsupported and post-v1 keys are rejected with the reason the docs give. The `uses` job key produces a warning, not an error (TD-17).
- R19. Each documented TBD that changes what compiles or what the Plan contains gets a default recorded in the owning doc before any expected Plan is stored (KTD13 lists them).

### Acceptance Examples

- AE1. **Covers R13.** **Given** a step `- task: FileCopy@1` with valid inputs, **then** it compiles. **Given** `- task: CmdScript@1`, **then** the error is "task not implemented yet". **Given** `- task: CopyFile@1`, **then** the error suggests `FileCopy@1`.
- AE2. **Covers R18.** **Given** `dependOn:` on a job, **then** the error is at that key's line and column and suggests `dependsOn`. **Given** `container:` on a job, **then** the error says it is not supported yet. **Given** `uses:` on a job, **then** the compile succeeds with one warning.
- AE3. **Covers R10, R11.** **Given** `examples/templates-repo/variables/common.yml` compiled for branch `refs/heads/main`, **then** its compile-time condition on `Build.SourceBranch` is true. **Given** branch `refs/heads/feature/x`, **then** it is false.
- AE4. **Covers R16.** **Given** a test template in the `templates` repository whose parameter `maxParallel` allows only `1`, `2`, `25%` and `50%`, called from a file in the same repository with `maxParallel: '30%'`, **then** the error names the calling file as `path@templates` with the line and column of `'30%'`.
- AE5. **Covers R8.** **Given** a script containing `$(date -u +%FT%TZ)` and `$(Build.BuildId)`, **then** only `$(Build.BuildId)` is replaced at run time.

### Success Criteria

- Every pipeline and template under `examples/` compiles to a stored expected Plan that a reviewer has read. Templates with no caller in the examples compile through a test pipeline that calls them. `examples/plugins/` is excluded because the plugin SDK is post-v1.
- At least 200 expression table tests pass, at least one per function and per type-conversion rule.
- Each error case in `docs/yaml-reference.md` (unknown key, unknown task, unsupported key, limit exceeded, bad parameter) has a test that checks the exact file, line and column.
- The milestone acceptance lines in `docs/roadmap.md` for M1, M2 and M3 hold.

### Scope Boundaries

- No database, REST API, trigger matching, scheduler, agent, task code, web UI or end-to-end harness. Those are later roadmap milestones.
- No command for authors to compile a file locally. It is a small later addition, not asked for now.
- Runtime `$[ ]` expressions and conditions are carried in the Plan, not evaluated at compile time. They are only parse-checked (KTD11). The server evaluates them in M7.
- The compose file is written but not run in this plan.
- Post-v1 features are rejected, not built.
- Considered and not built: a separate byte cap on the encoded Plan. The expanded text cap and node caps in KTD13 already bound its size; revisit if stored Plans grow past a few megabytes.
- Considered and not built: resolver checks for environments, connections and variable groups. Only pools are named in the documented validate step; M6 adds the rest when it has server state.

#### Deferred to Follow-Up Work

- A dependency license check (`go-licenses`) in `make lint`. M1–M3 add one dependency with an allowed license; add the check when the server milestones add more (tech-debt row in U9).
- Enforcing conditional "required when" task inputs. v1 enforces unconditional required inputs only (tech-debt row in U9).

<!-- ce-section: work-relationships -->
### How This Work Fits Together

This plan covers the pipeline compiler, roadmap milestones M1 to M3. The breakdown below is the current understanding, not a committed roadmap.

- Server and agent that run jobs (M4 to M8). Depends on this plan's Plan shape and expression engine.
  - Connections, git mirror and triggers (M6). Supply the real file source and resolver this plan defines as interfaces.
  - Scheduler (M7). Evaluates the runtime expressions and status functions this plan carries in the Plan.
- Deployments with artifacts, approvals and secrets (M9 to M11). Depends on the Plan, including the templates-used list for `required_template` and the stored Plan for redeploy.
- T1 task code (M12). Implements the task definitions this plan adds for validation.
- Web UI (M14). Shows the compile diagnostics this plan defines.
- End-to-end harness (M15). Recompiles every example against the real engine.

### Dependencies / Assumptions

- The local `golang:1.27` image includes `make` and `git`. Verified on 2026-10-21.
- Go packages are downloaded from the public Go module proxy inside the container. Dependencies stay few and use licenses allowed by `docs/TRADEMARKS.md`.
- The module path is `github.com/batikair/pipelines`, the roadmap default for open item O1. It is cheap to change before code depends on it.

### Sources / Research

- `docs/roadmap.md` M1 to M3 and Verification: milestone steps and acceptance lines.
- `docs/yaml-reference.md` "Compile limits", "Expansion order" and "Unsupported keys": the compile pipeline, limits and error examples.
- `docs/expressions.md`: functions, coercion, the three syntaxes, and the TBDs that R19 settles.
- `docs/adr/0008-shorthands-compile-to-tasks.md`: shorthand mapping.
- `docs/adr/0005-redeploy-guard-plan-rewrite.md` and `docs/artifacts-and-redeploy.md`: what redeploy rewrites in a stored Plan.
- `docs/tasks/README.md` "Tiers" and "Catalogue": the T1 set and the "task not implemented yet" rule; T1 pages share one Inputs table format (`Input | Aliases | Type | Default | Allowed values | Required | Description`).
- `docs/api/rest.md` error format: the `diagnostics` array of `file`, `line`, `col`, `message`.
- `docs/api/agent-protocol.md`: JobMessage steps carry `kind`, task ref, version and string inputs.
- `docs/environments-and-approvals.md`: `templates_used` feeds the `required_template` check, which matches the repository name and ref.
- `examples/templates-repo/variables/common.yml`: a compile-time expression on `Build.SourceBranch`.

---

## Planning Contract

### Key Technical Decisions

- KTD1. **Package layout follows `docs/architecture.md`.** Shared pipeline code lives under `internal/pipeline/` (`expr`, `diag`, `ytree`, `template`, `schema`, `plan`). The compile entry point is `internal/server/compiler`, the task catalogue is `internal/server/tasks`, and the lint tests are in `internal/lint`. The agent will import `internal/pipeline/expr` and `internal/pipeline/plan` later, so neither imports server packages.
- KTD2. **One external dependency: `go.yaml.in/yaml/v3`.** It is the maintained successor of `gopkg.in/yaml.v3` with the same `Node` API (MIT and Apache-2.0). Fall back to `gopkg.in/yaml.v3` only if the module cannot be fetched. Everything else uses the standard library.
- KTD3. **The toolchain runs in Docker.** `scripts/dev.sh <command>` runs any command in `golang:1.27`. Docker Desktop on this host does not share the `D:` drive, so a bind mount fails (verified 2026-10-21). The script therefore streams the working tree (without `.git/` and `bin/`) into the container with `tar`, runs the command in `/src`, and streams back every file the command created or changed. Named volumes hold the module and build caches. The script exports `MSYS_NO_PATHCONV=1`, because Git Bash otherwise rewrites the container paths in the `docker` arguments. Files deleted inside the container are not deleted on the host (a `shortcut:` with a tech-debt row). The `Makefile` assumes Go is present, so the same targets work in CI. `make cross` builds `ci-agent` for `linux/amd64` and `windows/amd64` into `bin/`, which `.gitignore` lists. `.gitattributes` sets `* text=auto eol=lf`, so a checkout under `core.autocrlf=true` cannot turn stored expected Plans or SPDX first lines into CRLF.
- KTD4. **Brand and SPDX checks are Go tests in `internal/lint`.** The banned-word list is built from word fragments in the test, so the test file never matches itself. Matching is case-insensitive with word boundaries, and the list must give zero hits on today's tree outside the exclusions in `docs/TRADEMARKS.md`. Text the research found in the tree, such as `xcodebuild`, `vso.code` token scopes and `-devops-deployment`, must not match. The walk skips `.git/`, `bin/` and any file with a NUL byte in its first 8 KB, so build output cannot produce false hits. `docs/TRADEMARKS.md` is not excluded; `docs/roadmap.md` Phase A text that says otherwise is corrected. The SPDX check covers `.go`, `.sh`, `.ps1`, `.yml`, `.yaml`, `Makefile` and `Dockerfile` files outside `testdata/`, and accepts the header on line 1, or on line 2 after a shebang, `#cloud-config` or `<powershell>`.
- KTD5. **Expression engine: lexer, Pratt parser, tree-walking evaluator.** (As built: a recursive-descent parser, because the grammar has no infix operators, only calls and `.name`, `[index]` and `.*` suffixes.) Values are string, number (float64), boolean, null, array, object and version. Function and property names match case-insensitively. Each function declares its arity and whether it is allowed at compile time, at runtime, or both. Status functions go through a `StatusProvider`. Numbers convert to text in the shortest decimal form with no exponent for whole numbers. One parser serves `${{ }}`, `$[ ]` and conditions.
- KTD6. **A position-carrying tree sits between YAML and the schema.** Each file is parsed into `yaml.Node`, then converted into an own tree of ordered maps, lists and scalars. Every node keeps its origin (file label `path` or `path@alias`, line, column in characters). Template expansion works on this tree. The typed schema is decoded only after expansion, so every later error still has a position.
- KTD7. **Expansion semantics.**
  - A scalar that is exactly one `${{ }}` (quoted or not) takes the expression's typed value: an array becomes a list, an object a map. A `${{ }}` inside a longer string is converted to text, and an array or object there is an error.
  - A substituted value keeps the origin of the literal it came from. A computed value takes the origin of the expression.
  - A template parameter that the caller does not pass takes its default. A passed value is used even when it is `''`.
  - A duplicate key after `if`, `insert` or `each` is an error at the second occurrence.
  - Both the mapping form and the list form of `if`, `elseif` and `else` are accepted. An `else` with no `if` before it is an error.
  - `extends` is one level deep. A file with `extends` may also hold only `name`, `trigger`, `pr`, `schedules`, `resources`, `parameters` and `appendCommitMessageToRunName`. An extends template may hold `parameters`, `variables`, `pool`, `lockBehavior` and one body key.
  - A template that declares `resources`, a path that climbs above its repository root, a template kind used in the wrong place, and an inclusion cycle (reported as `a -> b -> a`) are errors.
- KTD8. **Compile API: one call, a context, a file source and a resolver.** `Compile` takes a context (the compile-time predefined variables, the runtime parameter strings and the commit of the pipeline's own repository), a `FileSource` and a `Resolver`. The `Resolver` pins a repository resource (alias, name, type, endpoint and the evaluated ref) to a SHA, and confirms that a pool exists. The `FileSource` reads a file by repository resource, pinned SHA and path; `self` reads at the context's commit. So the M6 git mirror can serve every read at the pinned commit without parsing the pipeline again. The test fake keys folders by alias and fails the test when a read uses a SHA its resolver did not return. It returns the Plan, the parsed triggers (`trigger`, `pr`, `schedules`, so M6 can read them even from a failed compile where parsing got that far), and the diagnostics. `${{ }}` is rejected in `trigger`, `pr`, `schedules`, `name` and `resources.pipelines`, because the server reads those before it has a trigger context.
- KTD9. **The Plan format (ADR 0011).** The Plan is JSON with `planVersion: 1`. Order-carrying data (stages, jobs, steps, matrix legs, variable entries, `templatesUsed`) are lists; map keys are sorted by the encoder. The Plan writes out what the agent, scheduler and redeploy rewrite need, so none of them re-derives YAML rules:
  - each stage's resolved `dependsOn` and `condition`;
  - each job's `kind` (`job`, `deployment`), `pool` (name, demands, `server`), timeouts and condition;
  - deployment hooks keyed by name, each with its steps and an `autoDownload` flag for `deploy`;
  - task inputs under their canonical names (aliases resolved), as strings, with task defaults not filled in. One exception: an absent `buildType` on `ArtifactDownload@1` and `BuildArtifactDownload@1` is written as `current`, so the redeploy rewrite of ADR 0005 sees every download that reads the current run;
  - variable entries per scope in declared order, with a `runtime` flag for `$[ ]` values and `group` entries kept as references. Consumers trust the `runtime` flag and do not look for `$[` again;
  - repository resources with alias, repository name, ref and pinned SHA, and `templatesUsed` entries with alias, path, SHA and whether the file was the `extends` template.
  Every name reference is written in the case of what it refers to: `dependsOn` entries take the target's declared name, `task` takes the catalogue name, and input names take the manifest name. Consumers compare Plan names exactly. Run-structure defaults the docs state (conditions, `timeoutInMinutes`, stage `dependsOn` on the previous stage) are written out. A job on an agent pool with no `checkout` step gets an explicit `checkout: self` first; `pool: server` jobs and deployment jobs get none.
- KTD10. **The task catalogue is embedded YAML.** `internal/server/tasks/catalog.yaml` lists all 167 task names with their tier. Each of the 20 T1 tasks has a manifest in `internal/server/tasks/manifests/`, in the `task.yaml` shape from `docs/plugin-sdk.md`, extended with input `aliases`, the allowed `pools` (`agent`, `server`), and per-input values that v1 rejects. The manifests are written from the T1 task pages' Inputs tables. Task names match case-insensitively; `Name` with no `@Major` is an error.
- KTD11. **Diagnostics policy.**
  - A diagnostic has `severity` (`error`, `warning`), `file`, `line`, `col` and `message`.
  - The compiler collects errors from every file and phase, but skips normalizing and validating any subtree that already has an error, so one mistake does not cascade.
  - Duplicates (same file, line, column and message) are reported once; an error inside a template adds "(included from `file:line`)".
  - Reporting stops at 100 diagnostics. A limit breach stops the compile at once.
  - A YAML syntax error with no column is reported at column 1.
  - Conditions and `$[ ]` values are parse-checked: syntax, function names and arity, and `counter()` only as the whole `$[ ]` value of a variable.
  - A runtime parameter error points at the parameter's declaration in the root file.
- KTD12. **Names, case and variables.**
  - YAML keys are case-sensitive; the did-you-mean suggestion catches case typos.
  - Task names, task inputs, parameter names, variable names, stage and job names (for uniqueness and `dependsOn`), and `values` membership compare case-insensitively. The Plan keeps the declared case.
  - Compile-time `variables` are those in scope at the node's position (root, then stage, then job), in file order. A forward reference, a `$[ ]` variable and a group variable read as `''`.
  - A user variable whose name starts with `Build.`, `System.`, `Agent.`, `Environment.`, `Strategy.`, `Pipeline.` or `resources.` is an error, except `System.Debug`, so a pipeline cannot spoof the branch checks that approved templates rely on. Both the prefix check and the `System.Debug` exception compare case-insensitively.
  - Queue-time parameter strings convert by type: `true`/`false` (any case) for booleans, decimal for numbers, JSON for `object` and `stringList`.
- KTD13. **Defaults for documented TBDs (R19).** These are written into the owning docs in U9, before any expected Plan is stored:

  | Open item | Default | Owning doc |
  |---|---|---|
  | Implicit stage and job names | `__default` for both | `docs/yaml-reference.md` |
  | Implicit `checkout: self` on a regular job | Yes for jobs on an agent pool, made explicit in the Plan (KTD9); none for `pool: server` jobs | `docs/yaml-reference.md` |
  | Other root keys in an extends template | `pool` and `lockBehavior` allowed, as KTD7 states | `docs/yaml-reference.md` |
  | Deployment `strategy` | Required | `docs/yaml-reference.md` |
  | `strategy.rolling.maxParallel` default | `1` | `docs/yaml-reference.md` |
  | Job `strategy.maxParallel` default | All legs at once; the Plan writes the leg count | `docs/yaml-reference.md` |
  | `publish` / `download` `artifact` | Required on `publish`; absent on `download` downloads every artifact | `docs/yaml-reference.md` |
  | Stage, job, step and matrix leg names | Letters, digits and `_`, not starting with a digit | `docs/yaml-reference.md` |
  | Repository `type` and `endpoint` | `type` defaults to `git`; `endpoint` is optional, and the server picks the connection in M6 | `docs/yaml-reference.md` |
  | Expanded text cap | 20 MB of scalar text across the expanded tree, counted as aliases, substitutions and expression results are produced; one expression result over the cap fails before the string is built | `docs/yaml-reference.md`, `docs/security.md` |
  | Checkout folder with several checkouts | Counted by distinct repositories in the job | `docs/yaml-reference.md` |
  | Template file limit | 100 distinct files per run | `docs/yaml-reference.md` |
  | Nesting depth limit | 100 levels of template inclusion | `docs/yaml-reference.md` |
  | YAML size limit | 20 MB across all files of a run | `docs/yaml-reference.md` |
  | Alias expansion cap | 10,000 nodes produced by aliases per run | `docs/yaml-reference.md`, `docs/security.md` |
  | Expression length cap | 10,000 characters | `docs/yaml-reference.md`, `docs/security.md` |
  | Expanded tree cap | 100,000 nodes after expansion | `docs/yaml-reference.md`, `docs/security.md` |
  | YAML surface | Anchors allowed under the cap; merge keys `<<`, explicit tags and multi-document files rejected; UTF-8 BOM stripped; tabs in indentation reported with a hint | `docs/yaml-reference.md` |
  | Literal `${{`, `$[`, `$(` | Write `$${{`, `$$[`, `$$(`. The stage that would evaluate the form removes the extra `$`: the compiler for `$${{` and `$$[` (that value gets `runtime: false`), the agent's macro expander for `$$(`, which reaches the Plan unchanged | `docs/expressions.md` |
  | Number and version literals | No exponent or hex; a version needs at least three parts | `docs/expressions.md` |
  | `''` to number, number to version | `''` converts to `0`; number to version fails | `docs/expressions.md` |
  | `replace` case | Case-sensitive | `docs/expressions.md` |
  | `${{ variables.x }}` when `x` is `$[ ]` | `''` | `docs/expressions.md` |
  | `Build.IsRedeploy` at compile time | Always `False`, because redeploy reuses the stored Plan; branch on it in a runtime condition | `docs/expressions.md`, `docs/artifacts-and-redeploy.md` |
  | `uses` on a job | Parsed, ignored, one warning | `docs/yaml-reference.md` |
  | Diagnostic `severity` | Added to the REST `diagnostics` entries | `docs/api/rest.md` |
  | Root parameter with no default on a triggered run | Error at the declaration | `docs/yaml-reference.md` |
  | Default `lockBehavior` | `sequential` | `docs/yaml-reference.md` |
  | Default run `name` | Stored as declared; the server formats it in M6 | `docs/yaml-reference.md` |

  Any other TBD in `docs/yaml-reference.md` or `docs/expressions.md` that the compiler code branches on gets a row and a doc line in the same unit. TBDs that only the server or agent act on (trigger, schedule and checkout behaviour) stay with their milestones.

### High-Level Technical Design

Package dependencies (arrows point at what a package imports):

```mermaid
flowchart TB
  compiler[internal/server/compiler] --> template[internal/pipeline/template]
  compiler --> schema[internal/pipeline/schema]
  compiler --> tasks[internal/server/tasks]
  compiler --> plan[internal/pipeline/plan]
  template --> ytree[internal/pipeline/ytree]
  template --> expr[internal/pipeline/expr]
  schema --> ytree
  schema --> expr
  schema --> plan
  ytree --> diag[internal/pipeline/diag]
  expr --> diag
  tasks --> diag
```

One compile, as stages of data:

```mermaid
flowchart TB
  A[Read pipeline.yml via FileSource] --> B[Parse to position tree, enforce file limits]
  B --> C[Bind runtime parameters, reject expressions in trigger keys]
  C --> D[Evaluate repository refs, pin through Resolver]
  D --> E[Expand extends, templates and template expressions]
  E --> F[Decode typed schema, reject unknown and unsupported keys]
  F --> G[Normalize shorthands to tasks, canonicalize inputs]
  G --> H[Validate names, dependsOn, pools, tasks, runtime expressions]
  H --> I[Build Plan, templatesUsed, triggers]
  B -. errors .-> Z[Diagnostics]
  E -. errors .-> Z
  F -. errors .-> Z
  H -. errors .-> Z
```

Plan outline, as directional guidance for ADR 0011 (field names are settled in U8):

```text
plan
  planVersion: 1
  name, appendCommitMessageToRunName, lockBehavior
  parameters: [ {name, type, value} ]
  resources: self {sha, ref}; repositories [ {alias, name, type, endpoint, ref, sha} ]; pipelines [ ... ]
  variables: [ {name, value, readonly, runtime} | {group} ]
  templatesUsed: [ {alias, path, sha, extends} ]
  stages: [
    {name, displayName, dependsOn [], condition, lockBehavior, variables [],
     jobs: [
       {name, kind: job, dependsOn [], condition, pool {name, demands [], server},
        timeoutInMinutes, cancelTimeoutInMinutes, continueOnError, variables [],
        strategy {matrix [ {leg, variables} ], maxParallel, parallel}, workspace,
        steps: [ {kind: checkout, alias, path, ...} | {kind: task, task, version, inputs {}, name, displayName, condition, env {}, ...} ]}
       {name, kind: deployment, environment {name, resourceName, tags}, strategy {kind, maxParallel},
        hooks: {preDeploy|deploy|routeTraffic|postRouteTraffic|onFailure|onSuccess: {pool, steps [], autoDownload}}}
     ]}
  ]
```

### Output Structure

```text
go.mod
go.sum
Makefile
scripts/dev.sh
cmd/ci-server/main.go
cmd/ci-agent/main.go
internal/version/version.go
internal/lint/brand_test.go
internal/lint/spdx_test.go
internal/pipeline/diag/
internal/pipeline/expr/
internal/pipeline/ytree/
internal/pipeline/template/
internal/pipeline/schema/
internal/pipeline/plan/
internal/server/tasks/catalog.yaml
internal/server/tasks/manifests/*.yaml
internal/server/compiler/
internal/server/compiler/testdata/
deploy/docker-compose.yml
docs/adr/0011-plan-format.md
```

### Assumptions

These are agent bets made without a scoping confirmation; correct any that are wrong.

- The defaults in KTD13 are acceptable product behavior. Each is written into its owning doc, so changing one later means editing that doc and regenerating the expected Plans.
- Making `checkout: self` explicit in the Plan for regular jobs matches what the agent milestone will want (KTD9).
- Rejecting user variables named like predefined ones (KTD12) will not break real pipelines, apart from `System.Debug`, which stays allowed.
- `extends` one level deep (KTD7) covers the template-repo pattern in `examples/`.
- The S3-compatible service in the compose file can be any image with an Apache-2.0-compatible license; the choice is made in U1.

### Sequencing

U1 and U2 make the M1 commit. U3 and U4 make the M2 commit. U5 to U9 make the M3 commit. Within M3, U7 can be built alongside U5 and U6, because the task catalogue depends only on `diag`.

---

## Implementation Units

### U1. Go module, binaries and Docker toolchain

- **Goal:** The repository builds, tests and cross-compiles with one command each from the host, through Docker.
- **Requirements:** R1, R2, R5.
- **Dependencies:** None.
- **Files:**
  - `go.mod`
  - `Makefile`
  - `scripts/dev.sh`
  - `.gitignore`
  - `.gitattributes`
  - `cmd/ci-server/main.go`
  - `cmd/ci-agent/main.go`
  - `internal/version/version.go`
  - `internal/version/version_test.go`
  - `deploy/docker-compose.yml`
  - `README.md` (development section)
  - `docs/tech-debt.md` (row for the `dev.sh` copy-back shortcut)
- **Approach:**
  1. `go.mod` with module `github.com/batikair/pipelines` and the `go` line of the image's release (TD-06 asks for the current release).
  2. Both binaries accept `version` and print the build version; anything else prints usage and exits non-zero. Real commands come in later milestones.
  3. `Makefile` targets per KTD3: `build`, `test` (`go test ./...`), `lint` (`go vet` plus `staticcheck` run through `go run` at a pinned version), `cross`, and `web` as a placeholder that says the SPA arrives in M14.
  4. `scripts/dev.sh` per KTD3; it passes its arguments through and returns the command's exit code, so `scripts/dev.sh make test` works from Git Bash on Windows. `.gitignore` lists `bin/`; `.gitattributes` per KTD3, after which tracked files still checked out with CRLF are checked out again (their content is unchanged).
  5. `deploy/docker-compose.yml` with PostgreSQL 16, an S3-compatible store and the server service, each with a placeholder for the settings `docs/configuration.md` names.
- **Patterns to follow:** SPDX header style of `deploy/cloud-init.yaml` and `examples/**`; environment variable names from `docs/configuration.md`.
- **Test scenarios:**
  - `ci-agent version` and `ci-server version` print a version string and exit 0.
  - An unknown command exits non-zero and prints usage.
  - `scripts/dev.sh sh -c 'exit 3'` exits 3, and a file the command writes appears on the host.
- **Verification:** `scripts/dev.sh make test` passes; `scripts/dev.sh make cross` produces a Linux and a Windows `ci-agent` binary in `bin/` on the host.

### U2. Brand and license checks

- **Goal:** The build fails when a banned third-party CI name or a missing SPDX header enters the tree.
- **Requirements:** R3, R4.
- **Dependencies:** U1.
- **Files:**
  - `internal/lint/brand_test.go`
  - `internal/lint/spdx_test.go`
  - `internal/lint/walk.go` (shared repository walk, if both tests need it)
  - `docs/TRADEMARKS.md`
  - `docs/roadmap.md`
- **Approach:**
  1. Walk the repository from its root (found by locating `go.mod`), skipping `.git/`, `bin/`, binary files and the exclusions in `docs/TRADEMARKS.md`, per KTD4.
  2. Grep the current tree with the candidate list before fixing it, and adjust the list until it gives zero hits outside the exclusions.
  3. Record in `docs/TRADEMARKS.md` that the list is built from fragments inside the test, and fix the `docs/roadmap.md` Phase A line that excluded `docs/TRADEMARKS.md`.
  4. Change the `docs/TRADEMARKS.md` sentence that says dependency licenses are checked in CI with `go-licenses`: the check is planned and arrives with the server milestones (tech-debt row in U9, which also records the gap against the roadmap's static-check list).
- **Patterns to follow:** exclusions and allowed technology names in `docs/TRADEMARKS.md`.
- **Test scenarios:**
  - The brand test passes on the current tree.
  - The brand matcher flags each banned name in a sample string, in mixed case.
  - The matcher does not flag `xcodebuild`, `vso.code` or `-devops-deployment`.
  - A sample file under an excluded path is not checked, and a file with a NUL byte is skipped.
  - The SPDX check passes on the current tree.
  - The SPDX check fails a sample `.go` file with no header, and accepts a header on line 2 after a shebang.
- **Verification:** Both tests pass, and adding a banned word to a scratch file outside the exclusions makes the brand test fail.

### U3. Expression lexer and parser

- **Goal:** Every expression form in `docs/expressions.md` parses into a tree with positions, and malformed input gives a positioned error.
- **Requirements:** R6.
- **Dependencies:** U1.
- **Files:**
  - `internal/pipeline/diag/diag.go`
  - `internal/pipeline/expr/lexer.go`
  - `internal/pipeline/expr/parser.go`
  - `internal/pipeline/expr/ast.go`
  - `internal/pipeline/expr/lexer_test.go`
  - `internal/pipeline/expr/parser_test.go`
- **Approach:**
  1. The `diag` package holds the diagnostic type of KTD11, used by every later unit.
  2. The lexer handles the literals and tokens of KTD5 and KTD13: single-quoted strings with `''`, numbers, versions, booleans, `null`, identifiers, `[ ] . , ( ) *`.
  3. A Pratt parser builds calls, property access (`a.b`, `a['x.y']`, `a[0]`) and the `*` filter.
  4. The parser enforces the expression length cap of KTD13.
- **Test scenarios:**
  - `1.2` lexes as a number and `1.2.3` as a version.
  - `'it''s'` lexes as the string `it's`.
  - `eq(variables['Build.SourceBranch'], 'refs/heads/main')` parses into a call with an index access.
  - `parameters.envs.*.name` parses into a filter.
  - An unclosed string, an unknown character and a missing `)` each give an error at the right column.
  - An expression over the length cap is rejected.
- **Verification:** Parser tests pass and cover every literal and access form in `docs/expressions.md`.

### U4. Expression values, functions and macros

- **Goal:** Expressions evaluate exactly as `docs/expressions.md` documents, at compile time and at runtime, and `$(name)` macros expand without touching unknown names.
- **Requirements:** R6, R7, R8.
- **Dependencies:** U3.
- **Files:**
  - `internal/pipeline/expr/value.go`
  - `internal/pipeline/expr/coerce.go`
  - `internal/pipeline/expr/eval.go`
  - `internal/pipeline/expr/functions.go`
  - `internal/pipeline/expr/status.go`
  - `internal/pipeline/expr/macro.go`
  - `internal/pipeline/expr/value_test.go`
  - `internal/pipeline/expr/functions_test.go`
  - `internal/pipeline/expr/coerce_test.go`
  - `internal/pipeline/expr/macro_test.go`
- **Approach:**
  1. Values, conversion and comparison rules per the conversion table in `docs/expressions.md` and KTD13.
  2. A function table carries arity and the compile-time/runtime flag of KTD5; evaluation in compile mode rejects runtime-only functions (status functions, `counter`).
  3. `counter` is answered by an interface the server implements in M7; tests use a fake.
  4. The macro expander replaces `$(name)` from a lookup, leaves unknown names and `$(...)` shell forms as written, and applies the `$$(` escape of KTD13. It runs on the agent and the server, never in the compiler.
  5. String-producing functions (`replace`, `format`, `join`, `convertToJson`, `upper`, `lower`) check the result length against the expanded text cap of KTD13 before building the string.
- **Execution note:** Write the table tests from `docs/expressions.md` first, one row per documented example, then implement until they pass.
- **Test scenarios:**
  - One table row per function with normal arguments, for all 28 functions plus the 5 status functions.
  - `and`/`or` with one argument fail; `or` stops at the first truthy value.
  - `eq('ABC', 'abc')` is true; `eq(1, '01')` is true (right converts to left); `gt('a', 1)` is true (string comparison); `gt(1, 'a')` is an error (`'a'` cannot convert to a number).
  - Nested `replace` over a long parameter that would pass the expanded text cap fails without building the string.
  - `''`, `0` and `null` are falsy; `'false'` is truthy.
  - `eq(variables['Build.IsRedeploy'], true)` compares as the string `'True'`.
  - `format('{0}-{1}', 'a', 2)` gives `a-2`; `{{` gives a literal brace.
  - `split('a,b', ',')` gives an array; `join(',', split('a,b', ','))` round-trips.
  - `containsValue` over an object and over an array.
  - `succeeded()` in compile mode is an error; in runtime mode it asks the `StatusProvider`.
  - `counter('x', 0)` in compile mode is an error.
  - Covers AE5. `$(date -u +%FT%TZ)` stays literal while `$(Build.BuildId)` is replaced.
  - `$$(Build.BuildId)` becomes the literal `$(Build.BuildId)`.
  - Whole numbers convert to text with no decimal point; `2.5` stays `2.5`.
- **Verification:** At least 200 table tests pass in `internal/pipeline/expr`.

### U5. YAML front end and position tree

- **Goal:** Any pipeline or template file becomes a position-carrying tree, and file-level problems are reported with file, line and column.
- **Requirements:** R9, R16, R17.
- **Dependencies:** U3 (the `diag` package).
- **Files:**
  - `internal/pipeline/ytree/tree.go`
  - `internal/pipeline/ytree/parse.go`
  - `internal/pipeline/ytree/source.go`
  - `internal/pipeline/ytree/parse_test.go`
  - `internal/pipeline/ytree/testdata/`
- **Approach:**
  1. `FileSource` reads a file by repository resource, pinned SHA and path (KTD8); a directory-backed implementation maps aliases to local folders for tests and fails on a SHA its resolver did not return.
  2. Parsing converts `yaml.Node` to the tree of KTD6 and applies the YAML surface rules and per-run size and alias caps of KTD13.
  3. Duplicate keys in a plain mapping are errors.
- **Test scenarios:**
  - A nested mapping keeps line and column for every key and value.
  - A file with a duplicate key gives an error at the second key.
  - A UTF-8 BOM and CRLF line endings produce the same tree as the plain file.
  - A tab in indentation gives an error with a hint.
  - A multi-document file, a merge key and an explicit tag are each rejected.
  - An empty or comments-only file gives an error at 1:1.
  - An alias chain past the cap is rejected at the alias.
  - A YAML syntax error is reported with its line and column 1.
- **Verification:** Parser tests pass, and every example file under `examples/` parses with no diagnostics.

### U6. Template expander

- **Goal:** A pipeline with templates, `extends` and template expressions expands into one tree, with typed parameters checked and every node still pointing at its origin.
- **Requirements:** R10, R11, R16, R17.
- **Dependencies:** U4, U5.
- **Files:**
  - `internal/pipeline/template/expand.go`
  - `internal/pipeline/template/directives.go`
  - `internal/pipeline/template/params.go`
  - `internal/pipeline/template/paths.go`
  - `internal/pipeline/template/expand_test.go`
  - `internal/pipeline/template/params_test.go`
  - `internal/pipeline/template/testdata/`
- **Approach:**
  1. Template path resolution per `docs/yaml-reference.md` and KTD7, normalized to `path@alias` labels.
  2. Parameter checking per the parameter types in `docs/yaml-reference.md`, with the conversions of KTD12.
  3. Directive evaluation (`if`, `elseif`, `else`, `each`, `insert`, whole-value and partial `${{ }}`) per KTD7, with compile-time variables per KTD12.
  4. Record each distinct template file used, in first-use order, for `templatesUsed`.
  5. Enforce the template-count, depth, expanded-tree and expanded-text limits of KTD13.
- **Test scenarios:**
  - `${{ if }}` / `${{ elseif }}` / `${{ else }}` as mapping keys and as list items pick the right branch.
  - `${{ each env in parameters.environments }}` repeats a stage per item; `each pair in` a mapping produces `${{ pair.key }}` keys.
  - `${{ insert }}` merges a mapping; inserting an existing key is an error at the second occurrence.
  - `dependsOn: ${{ parameters.dependsOn }}` yields a list; `- ${{ step }}` splices a mapping.
  - `Deploy_${{ parameters.env }}` yields a string; an object inside a longer string is an error.
  - A relative template path inside `pipelines/dotnet-iis.yml@templates` resolves to `stages/deploy-iis.yml@templates`.
  - `@self` inside a template resolves to the root pipeline's repository.
  - A path with `..` above the repository root, a template with `resources`, and a cycle are each errors.
  - Covers AE4. A `'30%'` value outside the allowed values gives an error at the caller's literal, labeled `path@templates`.
  - A missing required parameter and an unknown parameter name each give an error at the call.
  - Covers AE3. `common.yml` evaluated for `refs/heads/main` gives true, and for `refs/heads/feature/x` gives false.
  - An `extends` file with a `stages` key next to `extends` is an error; an extends template that itself extends is an error.
  - More than 100 distinct template files, and inclusion deeper than 100, are each rejected.
- **Verification:** Expander tests pass, and every example pipeline expands with no diagnostics.

### U7. Task catalogue and T1 manifests

- **Goal:** The compiler can tell an accepted T1 task from a later-tier task and an unknown one, and can check and canonicalize T1 inputs.
- **Requirements:** R13.
- **Dependencies:** U3 (the `diag` package).
- **Files:**
  - `internal/server/tasks/catalog.yaml`
  - `internal/server/tasks/manifests/` (20 files, one per T1 task)
  - `internal/server/tasks/catalog.go`
  - `internal/server/tasks/inputs.go`
  - `internal/server/tasks/catalog_test.go`
  - `internal/server/tasks/inputs_test.go`
- **Approach:**
  1. Manifests and catalogue per KTD10, written from each T1 page's Inputs table in `docs/tasks/`.
  2. Input checking: unknown input (with did-you-mean), alias and canonical name both set, pickList value outside the allowed list (skipped when the value contains `$(`), values that v1 rejects, and missing unconditional required inputs. `buildType` also accepts the `resources.pipelines` aliases the pipeline declares; U8 passes them into the check.
  3. Canonicalize input names and convert input values to strings for the Plan (KTD9).
  4. Shortcut: conditional "required when" rules are recorded in the manifests but not enforced (deferred work and tech-debt row in U9).
- **Test scenarios:**
  - Covers AE1. `FileCopy@1` is found; `CmdScript@1` gives "task not implemented yet"; `CopyFile@1` suggests `FileCopy@1`.
  - `filecopy@1` matches `FileCopy@1`.
  - `FileCopy` with no `@1` is an error.
  - `ArtifactDownload@1` with `source: current` canonicalizes to `buildType: current`.
  - Setting both `source` and `buildType` is an error.
  - `FileArchive@1` with `archiveType: 7z` is rejected with the reason from its page.
  - A pickList value containing `$(` is not checked.
  - `download: api` passes when a pipeline resource `api` is declared, and fails when it is not.
  - `Wait@1` in an agent pool is an error; `CommandLine@1` in `pool: server` is an error.
  - Every one of the 20 manifests loads, and every input named in `examples/**` exists in its manifest.
- **Verification:** Catalogue tests pass, and the catalogue holds 167 names with the tier counts in `docs/tasks/README.md`.

### U8. Schema, normalization, validation and the Plan

- **Goal:** An expanded tree becomes a validated, deterministic Plan, and `Compile` ties every stage together behind the API of KTD8.
- **Requirements:** R10, R12, R14, R15, R16, R18.
- **Dependencies:** U6, U7.
- **Files:**
  - `internal/pipeline/schema/decode.go`
  - `internal/pipeline/schema/keys.go`
  - `internal/pipeline/schema/normalize.go`
  - `internal/pipeline/schema/validate.go`
  - `internal/pipeline/schema/schema_test.go`
  - `internal/pipeline/plan/plan.go`
  - `internal/pipeline/plan/plan_test.go`
  - `internal/server/compiler/compiler.go`
  - `internal/server/compiler/context.go`
  - `internal/server/compiler/compiler_test.go`
  - `docs/adr/0011-plan-format.md`
  - `README.md` (ADR index row)
- **Approach:**
  1. Decode the expanded tree into typed structures for each documented root, stage, job, deployment and step key, with the allowed-key list per level driving did-you-mean and the unsupported and post-v1 key messages from `docs/yaml-reference.md`.
  2. Normalize shorthands per R12, with the `targetType: inline` input the research found ADR 0008 omits for `bash`, `pwsh` and `powershell`.
  3. Validate per the expansion order in `docs/yaml-reference.md`: unique names, `dependsOn` targets and cycles, hooks valid for the strategy, pools through the resolver (skipping `$(var)` pool names and `virtualMachine` deployments), tasks through U7, runtime expressions per KTD11, variable names per KTD12.
  4. Build the Plan per KTD9 and encode it deterministically.
  5. `Compile` per KTD8, including the parsed triggers and the reject rule for `${{ }}` in trigger keys.
  6. Write ADR 0011 in the repo's ADR style (status line, Context, Decision, Alternatives table with a Complexity column, Consequences, Revisit when), naming the Plan fields, the provenance rule of KTD7 and the redeploy fields of KTD9.
- **Test scenarios:**
  - Covers AE2. `dependOn:` gives an error with a `dependsOn` suggestion at the key; `container:` gives "not supported yet"; `uses:` gives one warning and the compile succeeds.
  - `pool.vmImage`, `strategy.canary` and `checkout.lfs` each give their documented reason.
  - `script`, `bash`, `pwsh`, `powershell`, `publish` and `download` each normalize to the documented task and inputs.
  - `download: none` on a deploy hook sets `autoDownload` to false and adds no step.
  - A steps-root pipeline produces stage `__default` and job `__default`.
  - A job on an agent pool without `checkout` gets `checkout: self` first; a `pool: server` job and a deployment job get none.
  - A stage without `dependsOn` depends on the previous stage in the Plan; `dependsOn: []` stays empty.
  - `dependsOn: build` against stage `Build` writes `["Build"]`; `filecopy@1` writes task `FileCopy`.
  - A task-form `ArtifactDownload@1` with no `buildType` writes `buildType: current`.
  - The step input `$$(Build.BuildId)` reaches the Plan unchanged; a variable value `$$[ x ]` becomes `$[ x ]` with `runtime: false`.
  - Two jobs with the same name (in different case) give an error; a `dependsOn` cycle gives an error naming the cycle.
  - A pool the resolver does not know gives an error; `pool: $(poolName)` is not checked.
  - A variable named `Build.SourceBranch` or `build.sourceBranch` is an error; `System.Debug` is accepted.
  - A condition with an unknown function gives an error; `counter()` outside a whole `$[ ]` variable value gives an error.
  - A `${{ }}` in `trigger` gives an error.
  - `resources.repositories[].ref: ${{ parameters.templatesRef }}` is pinned through the resolver with the evaluated ref, and every template read from that repository uses the pinned SHA.
  - Compiling the same input twice gives byte-identical Plans.
- **Verification:** Schema, plan and compiler tests pass, and ADR 0011 matches the Plan the code emits.

### U9. Example corpus, negative fixtures and doc defaults

- **Goal:** Every example compiles to a reviewed expected Plan, every documented error case is pinned by a test, and the docs carry every default this work chose.
- **Requirements:** R15, R16, R17, R19, Success Criteria.
- **Dependencies:** U8.
- **Files:**
  - `internal/server/compiler/examples_test.go`
  - `internal/server/compiler/testdata/golden/` (one expected Plan per example pipeline)
  - `internal/server/compiler/testdata/callers/` (test pipelines that call `steps/with-timing.yml` and `steps/iis-deploy-task.yml`)
  - `internal/server/compiler/testdata/negative/` (one fixture per error case, each with its expected diagnostics)
  - `docs/yaml-reference.md`
  - `docs/expressions.md`
  - `docs/variables.md`
  - `docs/artifacts-and-redeploy.md`
  - `docs/security.md`
  - `docs/api/rest.md`
  - `docs/tech-debt.md`
  - `docs/adr/0008-shorthands-compile-to-tasks.md`
- **Approach:**
  1. The examples test compiles each pipeline under `examples/` (except `examples/plugins/`) with a fixed context: branch `refs/heads/main`, a fixed commit SHA, reason `IndividualCI`, fixed pins for `templates`, and a resolver that knows the example pools. It compares against the stored Plan; an `-update` flag rewrites the stored Plans for review.
  2. Negative fixtures each carry the expected severity, file, line, column and message.
  3. Write every KTD13 default into its owning doc, add `severity` to the diagnostics in `docs/api/rest.md`, add `targetType: inline` to ADR 0008's table, and fix the `Build.IsRedeploy` compile-time example.
  4. Add tech-debt rows for the shortcuts this work takes (unenforced "required when" inputs; no license check yet, which also departs from the roadmap's static-check list), each with a `shortcut:` comment at the code site.
- **Test scenarios:**
  - Each example pipeline compiles with no errors and matches its stored Plan byte for byte.
  - The two caller fixtures compile with no errors.
  - Each negative fixture produces exactly its expected diagnostics: unknown key, unknown task, later-tier task, unsupported key, post-v1 key, limit exceeded (template count, depth, alias cap, tree cap, size, expanded text through nested `replace`), bad parameter value, missing required parameter, duplicate key after `if`, `insert` collision, `..` escaping the repository, cycle, predefined-name variable, `${{ }}` in `trigger`.
  - A template used twice with an error in its body reports the error once, with "(included from ...)".
  - A file with more than 100 errors reports exactly 100.
  - CRLF and BOM copies of an example, built in memory by the test, produce the same Plan as the original.
- **Verification:** `scripts/dev.sh make test` passes, a reviewer has read every stored Plan, and no doc the plan touches still says TBD for a KTD13 item, including the rows added for deployment strategy, `maxParallel`, artifact names, name characters, repository type and the expanded text cap.

---

## Verification Contract

| Gate | Command | Applies to | Pass |
|---|---|---|---|
| Unit tests | `scripts/dev.sh make test` | Every unit | All packages pass |
| Static checks | `scripts/dev.sh make lint` | Every unit | `go vet` and `staticcheck` report nothing |
| Cross-build | `scripts/dev.sh make cross` | U1, and before each commit | Linux and Windows `ci-agent` binaries build |
| Brand and SPDX | Part of `make test` (`internal/lint`) | Every commit | No banned word, no missing header |
| Expression count | `scripts/dev.sh go test ./internal/pipeline/expr -v` | U4 | At least 200 table cases run and pass |
| Expected Plans | `scripts/dev.sh go test ./internal/server/compiler -run Examples` | U9 | Every example matches its stored Plan; regenerate with `-update` only after review |
| Docs | Link checker over changed docs, and a search for `TBD` on each KTD13 item | U9 | No broken links; no KTD13 item left TBD |

## Definition of Done

- M1, M2 and M3 each land as one commit on `main` that names its milestone, with tests in the same commit. No push, no attribution trailer.
- Every gate in the Verification Contract passes at each commit.
- The roadmap acceptance lines for M1, M2 and M3 hold, with `examples/plugins/` excluded as Success Criteria states.
- ADR 0011 describes the Plan the code emits.
- Every deliberate shortcut has a `shortcut:` comment and a row in `docs/tech-debt.md`.
- No dead-end or experimental code from abandoned approaches is left in the diff.
