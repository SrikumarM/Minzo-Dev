# Expressions

> Status: design specification (Phase A). Not implemented yet.

This page defines the expression language used in pipeline files and templates: the three
syntaxes, literals, functions, status functions, type rules and condition defaults. Keys that
accept expressions are listed in [yaml-reference.md](yaml-reference.md).

## Contents

- [Three syntaxes](#three-syntaxes)
- [Literals](#literals)
- [Property access and indexing](#property-access-and-indexing)
- [Functions](#functions)
- [Status functions](#status-functions)
- [Type coercion](#type-coercion)
- [Default condition rules](#default-condition-rules)
- [dependencies and stageDependencies](#dependencies-and-stagedependencies)
- [Compile-time context](#compile-time-context)
- [counter()](#counter)
- [Escaping and quoting](#escaping-and-quoting)

## Three syntaxes

| Syntax | When evaluated | Where usable | Undefined value |
|---|---|---|---|
| `${{ <expr> }}` | Compile time, on the server, while templates expand. | Keys or values inside `stages`, `jobs`, `steps`, `variables`, `resources.containers`, and in `resources.repositories[].ref`. Also in template-call `parameters`, including `extends.parameters`, and in root `pool`, `lockBehavior` and `appendCommitMessageToRunName`. An error in `trigger`, `pr`, `schedules`, `name` and `resources.pipelines`, which the server reads before it has a trigger context. | `''` |
| `$[ <expr> ]` | Runtime, on the server, when the stage or job is about to start. | The **whole** value of a variable. `condition` values are runtime expressions as well and are written without the wrapper. | `''` |
| `$(name)` | Runtime, on the agent, just before each step. | A macro inside step inputs: task inputs, inline script text, `env` values. Also pool names fed by matrix variables. | Left literal |

All three in one file:

```yaml
parameters:
  - name: configuration
    type: string
    default: Release

variables:
  configuration: ${{ parameters.configuration }}                 # compile time
  patch: $[ counter(variables['Build.SourceBranchName'], 0) ]   # runtime, server

steps:
  - script: echo "Building $(configuration) patch $(patch)"     # macro, agent
    condition: ne(variables['Build.Reason'], 'PullRequest')     # runtime condition
```

`${{ }}` inside a runtime condition is substituted first, at compile time:

```yaml
- script: ./deploy.sh
  condition: and(succeeded(), eq('${{ parameters.configuration }}', 'Release'))
```

A `$(name)` that does not name a variable stays as written. This is what lets shell command
substitution such as `$(date -u +%FT%TZ)` reach the shell unchanged.

## Literals

| Kind | Examples | Notes |
|---|---|---|
| Boolean | `true`, `false`, `True`, `FALSE` | Case-insensitive. |
| Null | `null` | |
| Number | `0`, `42`, `-3`, `2.5` | Decimal only: no exponent (`1e3`) and no hex (`0x1F`). A number converts to text in its shortest decimal form, with no exponent and no decimal point for whole numbers (`10`, `2.5`). |
| String | `'refs/heads/main'`, `'it''s'` | Single quotes only. Two single quotes (`''`) stand for one. |
| Version | `1.2.3`, `1.2.3.4` | Unquoted dotted numbers with three or four parts. `1.2` is the number 1.2, not a version. |

```yaml
condition: and(eq(parameters.deploy, true), ne(variables['owner'], 'o''brien'))
```

## Property access and indexing

| Form | Example | Notes |
|---|---|---|
| Dot | `variables.dotnetConfiguration`, `parameters.appName` | For simple names. |
| Index with string | `variables['Build.SourceBranch']` | Required when the name contains `.`. |
| Index with number | `parameters.environments[0]` | Zero-based array index. |
| Nested | `parameters.environments[0].name` | |
| Dependency result | `dependencies.Build.result` | See [dependencies](#dependencies-and-stagedependencies). |
| Dependency output | `dependencies.Version.outputs['calc.semver']` | |
| Stage dependency output | `stageDependencies.Build.Compile.outputs['meta.packageName']` | |
| Filtered array | `parameters.environments.*.name` | See below. |

A missing property or index gives an undefined value. At the end of evaluation an undefined
value becomes `''` (for `${{ }}` and `$[ ]`). A bare name that is not a known value is an
error, so a typo such as `parameter.appName` for `parameters.appName` fails instead of reading
as `''`.

### Filtered arrays

`<array>.*.<property>` picks `<property>` from every element and returns a new array.

```yaml
parameters:
  - name: environments
    type: object
    default:
      - { name: staging, tags: iis }
      - { name: production, tags: 'iis,web' }

steps:
  # prints: staging,production
  - script: echo "${{ join(',', parameters.environments.*.name) }}"
```

## Functions

All functions work in `${{ }}` and in runtime expressions, except where the notes say otherwise.
"Truthy" follows the rules in [Type coercion](#type-coercion).

### Logical

| Function | Signature | Semantics | Example |
|---|---|---|---|
| `and` | `and(a, b, ...)` | `true` when every argument is truthy. At least two arguments. | `and(succeeded(), eq(variables['Build.SourceBranch'], 'refs/heads/main'))` |
| `or` | `or(a, b, ...)` | `true` when any argument is truthy. At least two arguments. | `or(eq(parameters.env, 'staging'), eq(parameters.env, 'qa'))` |
| `not` | `not(a)` | `true` when `a` is falsy. | `not(eq(variables['Build.IsRedeploy'], 'True'))` |
| `xor` | `xor(a, b)` | `true` when exactly one argument is truthy. | `xor(parameters.useCache, parameters.cleanBuild)` |

### Comparison

| Function | Signature | Semantics | Example |
|---|---|---|---|
| `eq` | `eq(a, b)` | `a` equals `b` after converting `b` to `a`'s type. `false` when conversion fails. | `eq(variables['Build.Reason'], 'PullRequest')` |
| `ne` | `ne(a, b)` | Opposite of `eq`. `true` when conversion fails. | `ne(variables['Agent.OS'], 'Windows')` |
| `gt` | `gt(a, b)` | `a` greater than `b`. Error when conversion fails. | `gt(length(parameters.environments), 1)` |
| `ge` | `ge(a, b)` | `a` greater than or equal to `b`. | `ge(length(parameters.regions), 2)` |
| `lt` | `lt(a, b)` | `a` less than `b`. | `lt(5, variables['retryLimit'])` |
| `le` | `le(a, b)` | `a` less than or equal to `b`. | `le(length(parameters.regions), 3)` |

### Membership

| Function | Signature | Semantics | Example |
|---|---|---|---|
| `in` | `in(value, c1, c2, ...)` | `true` when `value` `eq` any candidate. | `in(variables['Build.Reason'], 'IndividualCI', 'BatchedCI')` |
| `notIn` | `notIn(value, c1, c2, ...)` | `true` when `value` `eq` no candidate. | `notIn(parameters.env, 'production', 'dr')` |
| `contains` | `contains(text, part)` | `true` when string `text` contains `part`, case-insensitive. | `contains(variables['Build.SourceVersionMessage'], '[skip deploy]')` |
| `containsValue` | `containsValue(collection, value)` | `true` when an array element, or a value of an object, `eq` `value`. | `containsValue(parameters.regions, 'kul')` |

### String

| Function | Signature | Semantics | Example |
|---|---|---|---|
| `startsWith` | `startsWith(text, prefix)` | `true` when `text` starts with `prefix`, case-insensitive. | `startsWith(variables['Build.SourceBranch'], 'refs/heads/release/')` |
| `endsWith` | `endsWith(text, suffix)` | `true` when `text` ends with `suffix`, case-insensitive. | `endsWith(parameters.projectPath, '.csproj')` |
| `lower` | `lower(text)` | Lower-case copy. | `lower(parameters.appName)` |
| `upper` | `upper(text)` | Upper-case copy. | `upper(parameters.env)` |
| `trim` | `trim(text)` | Copy without leading and trailing whitespace. | `trim(variables['rawTag'])` |
| `replace` | `replace(text, old, new)` | Replaces every occurrence of `old` with `new`. Case-sensitive. An empty `old` leaves `text` unchanged. | `replace(parameters.appName, '.', '-')` |
| `split` | `split(text, delimiter)` | Array of the parts of `text` between delimiters. | `split(parameters.tags, ',')` |
| `join` | `join(separator, array)` | Joins the array's elements into one string. | `join(';', parameters.regions)` |
| `format` | `format(pattern, a0, a1, ...)` | Replaces `{0}`, `{1}`, ... with the arguments. `{{` and `}}` give literal braces. | `format('{0}-{1}', parameters.appName, variables['Build.BuildId'])` |

### Collections and values

| Function | Signature | Semantics | Example |
|---|---|---|---|
| `length` | `length(x)` | Characters of a string, elements of an array, or properties of an object. | `length(parameters.environments)` |
| `coalesce` | `coalesce(a, b, ...)` | First argument that is neither `null` nor `''`. | `coalesce(variables['overrideUrl'], parameters.healthCheckUrl, 'http://localhost/health')` |
| `convertToJson` | `convertToJson(x)` | Compact JSON text of any value; object keys keep their declared order. | `convertToJson(parameters.settings)` |
| `iif` | `iif(condition, whenTrue, whenFalse)` | `whenTrue` when `condition` is truthy, else `whenFalse`. | `iif(eq(parameters.env, 'production'), 'Release', 'Debug')` |
| `counter` | `counter(prefix, seed)` | Per-pipeline counter. Runtime only. See [counter()](#counter). | `counter(variables['Build.SourceBranchName'], 0)` |

Examples in YAML:

```yaml
variables:
  site: ${{ lower(replace(parameters.appName, '.', '-')) }}
  label: ${{ format('{0} on {1}', parameters.appName, join(',', parameters.regions)) }}
  json: ${{ convertToJson(parameters.settings) }}
  mode: ${{ iif(eq(parameters.env, 'production'), 'strict', 'relaxed') }}
```

## Status functions

Status functions read the outcome of earlier work. They are runtime only, so they appear in
`condition` values. Results are `Succeeded`, `SucceededWithIssues`, `Failed`, `Canceled` and
`Skipped`.

| Function | In a stage or job condition | In a step condition |
|---|---|---|
| `succeeded()` | Every direct dependency ended `Succeeded` or `SucceededWithIssues`, and the run is not canceled. A `Skipped` dependency makes it `false`. | The job so far (`Agent.JobStatus`) is `Succeeded` or `SucceededWithIssues`, and the run is not canceled. |
| `failed()` | At least one direct dependency ended `Failed`. | An earlier step failed (`Agent.JobStatus` = `Failed`). |
| `succeededOrFailed()` | The run is not canceled, whatever the dependency results. | The run is not canceled, whatever earlier steps did. |
| `always()` | Always `true`, even after a cancel. | Always `true`, even after a cancel. |
| `canceled()` | The run was canceled. | The run was canceled. |

With names, a status function checks only the named dependencies:

```yaml
jobs:
  - job: Notify
    dependsOn: [ Build, Test ]
    condition: failed('Test')                    # only Test matters
    steps:
      - script: ./notify.sh "tests failed"
  - job: Report
    dependsOn: [ Build, Test ]
    condition: succeeded('Build')
    steps:
      - script: ./report.sh
```

TBD: whether names must be direct dependencies, and whether names are allowed in step
conditions.

Typical uses:

```yaml
steps:
  - script: ./build.sh
  - script: ./collect-logs.sh
    condition: succeededOrFailed()               # not after a cancel
  - script: ./release-lock.sh
    condition: always()                          # even after a cancel
  - script: ./on-cancel.sh
    condition: canceled()
```

## Type coercion

Values have one of these types: string, number, boolean, null, array, object, version.
Variables are always strings.

Rules:

1. In a comparison (`eq`, `ne`, `gt`, `ge`, `lt`, `le`, and `in` / `notIn` per candidate), the
   **right** operand converts to the **left** operand's type.
2. Strings compare case-insensitively, by ordinal (character code) order. Only the ASCII
   letters `a`-`z` fold to upper case. Every other character must match exactly, so a
   lookalike branch name such as `refs/heads/maın` (dotless `ı`) never equals
   `refs/heads/main`. `contains`, `startsWith`, `endsWith` and property names fold the same way.
3. When the conversion fails, `eq` is `false`, `ne` is `true`, and `gt` / `ge` / `lt` / `le`
   raise an error.
4. `''`, `0` and `null` are falsy. Every other value is truthy.

Conversions:

| From \ To | boolean | number | string | version | null |
|---|---|---|---|---|---|
| string | `''` → `false`, else `true` | parsed as a decimal number; `''` is `0`; fails if not numeric | itself | parsed as `a.b.c[.d]`; fails otherwise | `''` → null; fails otherwise |
| number | `0` → `false`, else `true` | itself | decimal text | fails | fails |
| boolean | itself | `true` → `1`, `false` → `0` | `True` / `False` | fails | fails |
| null | `false` | `0` | `''` | fails | itself |
| array / object | `true` | fails | fails (use `convertToJson`) | fails | fails |
| version | `true` | fails | dotted text | itself | fails |

Consequences worth knowing:

- The string `'false'` is truthy. Compare it instead:
  `eq(variables['deploy'], 'true')`.
- `eq(variables['Build.IsRedeploy'], true)` works: `true` converts to `'True'`, and strings
  compare case-insensitively.
- Variables are strings, so put the number on the left to compare numbers.
  `gt(variables['count'], 5)` is a string comparison (`'10'` is less than `'5'`).
  `lt(5, variables['count'])` is a number comparison.
- Versions compare as versions only when the left operand is a version.
- A variable that is not set is null, and `''` converts to null, so
  `ne(variables['overrideUrl'], '')` is `false` both when the variable is unset and when it
  is empty.

## Default condition rules

1. A stage, job or step without `condition` uses `succeeded()`.
2. An explicit `condition` **replaces** that default; it does not add to it. Wrap it with
   `and(succeeded(), ...)` to keep the default behaviour.
3. A skipped parent skips its children: a skipped stage skips all its jobs, and a skipped job
   skips all its steps, whatever their own conditions say. Dependents that use `succeeded()`
   then skip too, because a `Skipped` dependency is not a success.
4. On cancel, every stage, job and step that has not started yet is skipped unless its
   condition contains `always()` or `canceled()`. Running work receives a cancel signal and has
   `cancelTimeoutInMinutes` to stop before it is force-failed. A job that passes
   `timeoutInMinutes` is canceled the same way.
5. A stage, job or step cannot read its own outputs in its own condition.

Explicit condition that still respects failures:

```yaml
- stage: Deploy
  dependsOn: Build
  # without and(succeeded(), ...) this stage would run after a failed Build
  condition: and(succeeded(), eq(variables['Build.SourceBranch'], 'refs/heads/main'))
```

Explicit condition that runs after a failure on purpose:

```yaml
- job: Rollback
  dependsOn: Deploy
  condition: failed()
  steps:
    - script: ./rollback.sh
```

## dependencies and stageDependencies

Runtime expressions read results and output variables of earlier jobs and stages through two
contexts. The referenced job or stage must be a dependency of the reader (`dependsOn`). TBD:
whether indirect dependencies are visible.

| Reader | Expression | Value |
|---|---|---|
| Job condition or job variable, same stage | `dependencies.<job>.result` | Result of `<job>`. |
| Job condition or job variable, same stage | `dependencies.<job>.outputs['<step>.<var>']` | Output variable `<var>` set by step `<step>` of `<job>`. |
| Stage condition | `dependencies.<stage>.result` | Result of `<stage>`. |
| Job in a later stage | `stageDependencies.<stage>.<job>.outputs['<step>.<var>']` | Output variable from a job of another stage. |

TBD: reading another stage's outputs in a **stage** condition, and outputs of single matrix
legs.

Same stage:

```yaml
jobs:
  - job: Version
    steps:
      - bash: echo "##ci[task.setvariable variable=semver;isOutput=true]1.4.$(Build.BuildId)"
        name: calc
  - job: Release
    dependsOn: Version
    condition: eq(dependencies.Version.result, 'Succeeded')
    variables:
      semver: $[ dependencies.Version.outputs['calc.semver'] ]
    steps:
      - script: echo Releasing $(semver)
```

Later stage:

```yaml
stages:
  - stage: Build
    jobs:
      - job: Compile
        steps:
          - bash: echo "##ci[task.setvariable variable=packageName;isOutput=true]MyApp.zip"
            name: meta
  - stage: Deploy
    dependsOn: Build
    variables:
      packageName: $[ stageDependencies.Build.Compile.outputs['meta.packageName'] ]
    jobs:
      - job: Show
        steps:
          - script: echo $(packageName)
```

### Deployment job output keys

A deployment job's outputs carry an extra prefix in the `outputs['...']` key:

| Deployment | Key form | Example key |
|---|---|---|
| No resources (one dispatch) | `<job>.<step>.<var>` | `DeployApi.meta.version` |
| `virtualMachine` targets (one dispatch per target) | `<hook>_<resource>.<step>.<var>` | `deploy_web-01.meta.version` |

```yaml
jobs:
  - deployment: DeployApi
    environment: staging
    strategy:
      runOnce:
        deploy:
          steps:
            - bash: echo "##ci[task.setvariable variable=version;isOutput=true]1.4.2"
              name: meta
  - job: Smoke
    dependsOn: DeployApi
    variables:
      deployed: $[ dependencies.DeployApi.outputs['DeployApi.meta.version'] ]
    steps:
      - script: echo $(deployed)
```

With `virtualMachine` targets, name the hook and the resource:

```yaml
jobs:
  - deployment: DeployIIS
    environment:
      name: production
      resourceType: virtualMachine
      tags: iis
    strategy:
      rolling:
        maxParallel: 1
        deploy:
          steps:
            - powershell: Write-Host "##ci[task.setvariable variable=version;isOutput=true]1.4.2"
              name: meta
  - job: Verify
    dependsOn: DeployIIS
    variables:
      onWeb01: $[ dependencies.DeployIIS.outputs['deploy_web-01.meta.version'] ]
    steps:
      - script: echo $(onWeb01)
```

## Compile-time context

`${{ }}` runs before any agent is involved, so it sees only:

- `parameters`
- variables defined in YAML (map form, list form and variable templates) that are in scope at
  that point
- the predefined **template-safe** variables:
  `Build.Reason`, `Build.SourceBranch`, `Build.SourceBranchName`, `Build.SourceVersion`,
  `Build.Repository.*`, `Build.DefinitionName`, `Build.RequestedFor`, `Build.IsRedeploy`,
  `System.*`

Everything else is undefined at compile time and evaluates to `''`: agent variables, environment
variables, outputs, `dependencies`, `counter()`, secrets, and variable-group values. The
compile-time column in [variables.md](variables.md) marks each
predefined variable.

```yaml
steps:
  - ${{ if eq(variables['Build.Reason'], 'PullRequest') }}:
    - script: ./lint-changed-files.sh
  - script: echo "Redeploy of $(Build.RedeployOfBuildId)"
    condition: eq(variables['Build.IsRedeploy'], 'True')
```

`Build.IsRedeploy` is always `False` at compile time, because a redeploy reuses the stored Plan
and does not compile again. Branch on it in a runtime condition, as the second step does.

`${{ variables.x }}` returns `''` when `x` is defined with a `$[ ]` value, because that value
exists only at runtime. A variable defined later in the file, or in a variable group, also reads
as `''`.

## counter()

`counter(prefix, seed)` returns a number that grows by one for each run.

- The first run that uses a new `prefix` gets `seed`. Each later run with the same prefix gets
  the previous value plus one.
- Counters are scoped to one pipeline and stored on the server.
- `counter()` is allowed only as the whole `$[ ]` value of a variable. It is not allowed in
  `${{ }}` or in conditions.
- TBD: whether a re-run of a stage or a redeploy evaluates the counter again.

```yaml
variables:
  major: 1
  minor: 4
  patch: $[ counter(format('{0}.{1}', variables['major'], variables['minor']), 0) ]

steps:
  - script: echo "##ci[build.updatebuildnumber]$(major).$(minor).$(patch)"
```

Changing `minor` to `5` starts a new prefix, so `patch` restarts at `0`.

## Escaping and quoting

Inside an expression:

- Strings use single quotes. Write `''` for a literal single quote:
  `${{ format('it''s {0}', parameters.appName) }}`.
- There are no backslash escapes.

At the YAML level, an expression is a YAML scalar first. Quote the whole scalar when the
expression contains `: ` or starts with a YAML indicator character:

```yaml
condition: "eq(variables['label'], 'env: prod')"   # ': ' would break a plain scalar
```

To write a literal `${{`, `$[` or `$(` that must not be evaluated, double the `$`: `$${{`, `$$[`,
`$$(`. The stage that would evaluate the form removes the extra `$`: the compiler for `$${{` and
`$$[` (a variable written `$$[ ... ]` is a plain string, not a runtime expression), and the
agent's macro expansion for `$$(`, so `$$(` reaches the stored Plan unchanged.

Logging commands have their own escapes (`%3B`, `%25`, ...), see
[logging-commands.md](logging-commands.md).
