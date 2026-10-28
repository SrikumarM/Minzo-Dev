# GruntRun@1

> Status: implemented after v1, in batch T3-1 ([ADR 0028](../adr/0028-tier2-tasks-ship-by-manifest.md)).

> Tier: T3. Implemented after the v1 core.

## Purpose

Runs Grunt tasks from a Gruntfile through the project's local `grunt-cli`. It can publish JUnit
results and collect coverage for Mocha or Jasmine tests.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS |
| Requirements | Node.js on the agent, and `grunt-cli` installed in the project, usually by an `npm ci` step first. |
| Automatic demands | `node.js` |
| Pool | Agent pools. Not available in `pool: server`. |

These inputs are compile errors until the work they need exists
([TD-165](../tech-debt.md#register)): `enableCodeCoverage: true`, `testFramework`, `srcFiles` and
`testFiles`. Istanbul, which the coverage run used, is deprecated. Run `nyc` in a script step
and publish its Cobertura report with `CoveragePublish@1`.

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `gruntFile` | — | filePath | `gruntfile.js` | — | Yes | Path of the Gruntfile, relative to the repository root. |
| `targets` | — | string | — | — | No | Grunt tasks to run, separated by spaces. When it is empty, the default task runs. |
| `arguments` | — | string | — | — | No | Extra arguments for Grunt, such as `--verbose`. |
| `workingDirectory` | `cwd` | filePath | — | — | No | Folder Grunt runs in. When it is empty, the Gruntfile's folder is used. |
| `gruntCli` | — | string | `node_modules/grunt-cli/bin/grunt` | — | Yes | Path of the `grunt-cli` entry script, relative to the working folder. |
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
2. The task checks that `gruntCli` exists. When it does not, the task fails. A relative
   `gruntFile` or `workingDirectory` is under `$(System.DefaultWorkingDirectory)`.
3. It runs `node <gruntCli> --gruntfile <gruntFile> <targets> <arguments>` in
   `workingDirectory`, with `node` from the step's `PATH`. `targets` and `arguments` are split
   into words at spaces. A non-zero exit code fails the task.
4. With `publishJUnitResults: true`, it publishes the result files that `testResultsFiles`
   matches under `$(System.DefaultWorkingDirectory)` as one test run, also after a failed run.
   No match is a warning, not a failure.

## Examples

Install dependencies, then run the build and test tasks:

```yaml
steps:
  - script: npm ci
  - task: GruntRun@1
    inputs:
      gruntFile: Gruntfile.js
      targets: build test
      publishJUnitResults: true
      testResultsFiles: reports/TEST-*.xml
```

## Migrating

See [task-map](../migration/task-map.md).
