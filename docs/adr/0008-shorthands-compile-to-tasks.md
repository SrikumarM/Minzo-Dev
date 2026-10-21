# ADR 0008: All YAML step shorthands compile to tasks

> Status: design specification (Phase A). Not implemented yet.

This record explains why `script`, `bash`, `pwsh`, `powershell`, `publish` and `download` steps
become ordinary task steps in the Plan. It is for anyone working on the compiler, the Plan format
or the agent executor.

**Status:** Accepted (2026-10-20)

## Context

- Pipeline authors use short step forms such as `- script: make test`.
- Every step needs the same behaviour: `condition`, `enabled`, `env`, `timeoutInMinutes`,
  `retryCountOnTaskFailure`, `continueOnError`, `target`, macro expansion, logging and masking.
- Separate execution paths for shorthands and tasks would duplicate that behaviour and drift.

## Decision

The compiler's normalize step rewrites shorthands to tasks:

| Shorthand | Compiles to |
|---|---|
| `script` | `CommandLine@1` (bash on Linux, cmd on Windows) |
| `bash` | `BashScript@1` with `targetType: inline` |
| `pwsh` | `PowerShellScript@1` with `targetType: inline` and `pwsh: true` |
| `powershell` | `PowerShellScript@1` with `targetType: inline` (Windows PowerShell 5.1 on Windows, pwsh elsewhere) |
| `publish` + `artifact` | `ArtifactPublish@1` |
| `download` + `artifact` + `patterns` | `ArtifactDownload@1` |
| `template: steps.yml[@alias]` | expanded inline at compile time |

`checkout` stays a native step kind, because it needs the job token and the git proxy. The Plan
and JobMessage therefore contain only `checkout` and `task` steps. Full key list:
[yaml-reference.md](../yaml-reference.md).

## Alternatives considered

| Alternative | Why rejected |
|---|---|
| Separate executor path for script shorthands | Duplicates conditions, retries, timeouts, env mapping and logging. |
| Keep shorthands in the Plan and translate on the agent | Agent version would decide semantics; Plan less explicit for the UI and for redeploy. |

## Consequences

**Positive**

- One execution path in the agent.
- The Plan is explicit: the UI and tests see exactly which task and inputs run.
- Script props (`workingDirectory`, `failOnStderr`, `errorActionPreference`,
  `ignoreLASTEXITCODE`) map directly to task inputs.

**Negative**

- Shorthand behaviour is bound to the task's input set; a new shorthand option needs a task input.
- Compile errors for shorthands mention the task they compile to, which authors must learn.

## Revisit when

- A step type appears that cannot be expressed as a task (for example a native service-container
  step).
