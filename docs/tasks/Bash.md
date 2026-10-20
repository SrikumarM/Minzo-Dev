# Bash@1

> Status: design specification (Phase A). Not implemented yet.

## Purpose

Runs a bash script, inline or from a file, on Linux agents and on Windows agents that have
bash. It also covers plain `sh` scripts, and it is the task behind the `bash` shorthand.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux. Windows with Git Bash or WSL installed. |
| Automatic demands | `bash`. A job that uses this task only goes to agents that report the `bash` capability. |
| Pool | Agent pools. Not available in `pool: server`. |

On Windows, the agent reports the `bash` capability when Git Bash or WSL is present. The
detection rules are TBD.

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|
| `targetType` | pickList | `filePath` | `filePath`, `inline` | No | Run a file or an inline script. |
| `filePath` | filePath | — | — | When `targetType: filePath` | Path to the script file. |
| `arguments` | string | TBD | — | No | Arguments passed to the script file. |
| `script` | multiLine | — | — | When `targetType: inline` | Inline script body. |
| `workingDirectory` | filePath | TBD | — | No | Directory the script runs in. |
| `failOnStderr` | boolean | TBD | `true`, `false` | No | Fail the step when the script writes anything to stderr. |
| `bashEnvValue` | string | TBD | — | No | Value for the `BASH_ENV` environment variable: a file that bash reads before it runs the script. |
| `noProfile` | boolean | `true` | `true`, `false` | No | Pass `--noprofile`, so bash skips the system and user profile files. |
| `noRc` | boolean | `true` | `true`, `false` | No | Pass `--norc`, so bash skips `~/.bashrc`. |

## Outputs

None of its own. A script can set output variables with
`##ci[task.setvariable variable=<name>;isOutput=true]<value>`. Later steps in the job read
them as `$(<stepName>.<name>)`.

## Behaviour

1. The agent expands `$(var)` macros in the inputs.
2. The agent builds the environment: non-secret variables (upper case, `.` replaced by `_`),
   the step's `env:` map, and `BASH_ENV` when `bashEnvValue` is set. Secrets are present only
   when mapped in `env:`.
3. Inline mode: the agent writes `script` to a temporary file and runs
   `bash --noprofile --norc -eo pipefail <file>` in `workingDirectory`.
   - `noProfile: false` drops `--noprofile`. `noRc: false` drops `--norc`.
   - `-e` and `-o pipefail` stop the script at the first failing command, including a
     failing command inside a pipeline.
4. File mode: the agent runs `<filePath> <arguments>` in `workingDirectory`. On Linux the
   file therefore needs a shebang line and the executable bit. Whether the task falls back to
   `bash <filePath>` is TBD.
5. Output lines go through the `##ci` command parser, then the secret masker, then to the log.
6. The step result:
   - Exit code `0`: Succeeded.
   - Any other exit code: Failed.
   - `failOnStderr: true` and at least one line on stderr: Failed.
   - A `##ci[task.complete result=...]` command sets the result explicitly.

## Examples

Inline script that sets an output variable:

```yaml
steps:
  - bash: |
      echo "##ci[task.setvariable variable=packageName;isOutput=true]orders-api.zip"
    name: meta
    displayName: Record package name
  - bash: echo "Package is $(meta.packageName)"
```

Script file from the template repo, with a secret mapped through `env`:

```yaml
steps:
  - checkout: templates
  - task: Bash@1
    displayName: Deploy container
    inputs:
      targetType: filePath
      filePath: $(Build.SourcesDirectory)/scripts/linux/docker-deploy.sh
      arguments: registry.internal/acme/orders-api:$(Build.BuildNumber)
    env:
      REGISTRY_TOKEN: $(REGISTRY_TOKEN)   # secrets need explicit mapping
```

Inline script on a Windows agent with Git Bash:

```yaml
pool:
  name: windows-builds
steps:
  - task: Bash@1
    inputs:
      targetType: inline
      script: |
        set -x
        ls -la "$BUILD_SOURCESDIRECTORY"
      noRc: false
```

## Shorthand

The `bash` shorthand compiles to this task with `targetType: inline`. This step:

```yaml
- bash: ./ci/test.sh --fast
  workingDirectory: $(Build.SourcesDirectory)
  failOnStderr: true
```

is the same as:

```yaml
- task: Bash@1
  inputs:
    targetType: inline
    script: ./ci/test.sh --fast
    workingDirectory: $(Build.SourcesDirectory)
    failOnStderr: true
```

## Migrating

See [docs/migration/README.md](../migration/README.md).
