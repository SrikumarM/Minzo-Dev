# GulpRun@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: T3. Backlog.

## Purpose

Runs gulp tasks from a gulpfile. It can publish JUnit results and collect coverage for Mocha
or Jasmine tests.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | Node.js on the agent, and gulp installed in the project or on the `PATH`. |
| Automatic demands | `node.js` |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `gulpFile` | — | filePath | `gulpfile.js` | — | No | Path of the gulpfile, relative to the repository root. |
| `targets` | — | string | — | — | No | gulp tasks to run, separated by spaces. When it is empty, the default task runs. |
| `arguments` | — | string | — | — | No | Extra arguments for gulp, such as `--production`. |
| `workingDirectory` | `cwd` | filePath | — | — | No | Folder gulp runs in. When it is empty, the gulpfile's folder is used. |
| `gulpjs` | — | string | — | — | No | Path of the `gulp.js` entry script. When it is empty, the task looks in `node_modules`, then on the `PATH`. |
| `publishJUnitResults` | — | boolean | `false` | `true`, `false` | No | Publish the JUnit XML results that the build writes to the run. |
| `testResultsFiles` | — | filePath | `**/TEST-*.xml` | — | When `publishJUnitResults` = `true` | Result files to publish, as a path or glob pattern. |
| `testRunTitle` | — | string | — | — | No. Shown when `publishJUnitResults` = `true`. | Name of the published test run. |
| `enableCodeCoverage` | — | boolean | `false` | `true`, `false` | No | Collect code coverage with Istanbul. |
| `testFramework` | — | pickList | `Mocha` | `Mocha`, `Jasmine` | No. Shown when `enableCodeCoverage` = `true`. | Test framework the tests use. |
| `srcFiles` | — | string | — | — | No. Shown when `enableCodeCoverage` = `true`. | Source files to measure, as a glob pattern. When it is empty, every file under the working folder counts. |
| `testFiles` | — | string | `test/*.js` | — | When `enableCodeCoverage` = `true` | Test scripts to run for coverage, as a glob pattern. |

## Outputs

None.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The task finds gulp from `gulpjs`, from `node_modules`, or from the `PATH`. When none is
   found, the task fails.
3. It runs gulp with `--gulpfile <gulpFile> <targets> <arguments>` in `workingDirectory`. A
   non-zero exit code fails the task.
4. With `enableCodeCoverage: true`, it runs `testFiles` under Istanbul and publishes the
   coverage report to the run.
5. With `publishJUnitResults: true`, it publishes the matched result files. No match is a
   warning, not a failure.

## Examples

Build the front end for production:

```yaml
steps:
  - script: npm ci
    workingDirectory: web
  - task: GulpRun@1
    inputs:
      gulpFile: web/gulpfile.js
      targets: build
      arguments: --production
```

## Migrating

See [task-map](../migration/task-map.md).
