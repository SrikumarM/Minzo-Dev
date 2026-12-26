# Logging commands

> Status: implemented on the agent in milestone M8: `task.setvariable`, `task.setsecret`,
> `task.logissue`, `task.complete`, `task.prependpath`, `task.setprogress` (accepted and ignored)
> and the formatting commands. The upload, artifact and build commands are not in v1: the agent
> ignores them with a warning, and their sections below are the design. Since milestone M14e the
> log viewer folds `##[group]` lines, and the agent writes a standard frame of its own around every
> step ([Groups](#groups), [Standard step output](#standard-step-output)). `task.restart` came with
> agent 1.0.11.

Logging commands are lines a script or task prints to talk to the agent: set variables, mask
secrets, report issues, set the result, upload files and style the log. This page defines the
syntax, the escapes and every command.

## Contents

- [Syntax](#syntax)
- [Escaping](#escaping)
- [Command summary](#command-summary)
- [task.setvariable](#tasksetvariable)
- [task.setsecret](#tasksetsecret)
- [task.logissue](#tasklogissue)
- [task.complete](#taskcomplete)
- [task.prependpath](#taskprependpath)
- [task.setprogress](#tasksetprogress)
- [task.restart](#taskrestart)
- [task.uploadfile](#taskuploadfile)
- [task.addattachment](#taskaddattachment)
- [task.uploadsummary](#taskuploadsummary)
- [artifact.upload](#artifactupload)
- [build.updatebuildnumber](#buildupdatebuildnumber)
- [build.addbuildtag](#buildaddbuildtag)
- [build.uploadlog](#builduploadlog)
- [Formatting commands](#formatting-commands)
- [Groups](#groups)
- [Standard step output](#standard-step-output)
- [Rules](#rules)

## Syntax

```text
##mz[area.action key=value;key=value]message
```

| Part | Meaning |
|---|---|
| `##mz[` | Fixed prefix. |
| `area.action` | The command, for example `task.setvariable`. |
| `key=value;...` | Properties, separated by `;`. Optional. A space separates them from `area.action`. |
| `]` | End of the command header. |
| `message` | The rest of the line. Its meaning depends on the command. |

The agent scans every line a step writes to stdout and stderr. Print commands to **stdout**: a
step with `failOnStderr: true` fails on any stderr output.

```bash
echo "##mz[task.setvariable variable=color]blue"
```

```powershell
Write-Host "##mz[task.setvariable variable=color]blue"
```

The prefix, `area.action` and property names ignore case: `##MZ[Task.SetVariable Variable=x]`
works. Whitespace before the prefix is allowed. Property values and the message keep their case.

The agent parses the output of steps only. Lines the agent writes itself, such as `Attempt 2 of 3`
or the output of `git` during checkout, are never parsed.

## Escaping

A command is one line, and `;` and `]` delimit the header. Encode these characters in property
values and in the message:

| Character | Escape |
|---|---|
| `;` | `%3B` |
| `\r` (CR) | `%0D` |
| `\n` (LF) | `%0A` |
| `]` | `%5D` |
| `%` | `%25` |

The agent decodes these sequences in property values and in the message, in one pass and
ignoring case (`%3b` works), so `%253B` becomes the text `%3B`. Any other `%` sequence stays as
written. `;` and `]` must be escaped inside property values. CR and LF must be escaped everywhere. Always escape `%` first,
so that a literal `%3B` in your text survives.

Bash helper:

```bash
mz_escape() {
  local s=$1
  s=${s//"%"/"%25"}
  s=${s//";"/"%3B"}
  s=${s//$'\r'/"%0D"}
  s=${s//$'\n'/"%0A"}
  s=${s//"]"/"%5D"}
  printf '%s' "$s"
}

notes=$'line one\nline two; with [brackets]'
echo "##mz[task.setvariable variable=releaseNotes]$(mz_escape "$notes")"
```

PowerShell helper:

```powershell
function ConvertTo-CiEscaped([string] $Value) {
  $Value.Replace('%', '%25').Replace(';', '%3B').Replace("`r", '%0D').Replace("`n", '%0A').Replace(']', '%5D')
}

$notes = "line one`nline two; with [brackets]"
Write-Host "##mz[task.setvariable variable=releaseNotes]$(ConvertTo-CiEscaped $notes)"
```

`script` steps on Windows run as cmd batch files, where `%` is special. Write `%%25` there to
print `%25`.

## Command summary

| Command | Properties | Message |
|---|---|---|
| `task.setvariable` | `variable`, `isSecret`, `isOutput`, `isReadOnly` | Value. |
| `task.setsecret` | — | Value to mask. |
| `task.logissue` | `type`, `sourcepath`, `linenumber`, `columnnumber`, `code` | Issue text. |
| `task.complete` | `result` | Optional text. |
| `task.prependpath` | — | Folder to prepend to `PATH`. |
| `task.setprogress` | `value` | Progress text. |
| `task.restart` | `delay`, `postDelay` | Message for the agent's log. |
| `task.uploadfile` | — | File path. |
| `task.addattachment` | `type`, `name` | File path. |
| `task.uploadsummary` | — | File path. |
| `artifact.upload` | `artifactname` | Folder or file path. |
| `build.updatebuildnumber` | — | New run number. |
| `build.addbuildtag` | — | Tag. |
| `build.uploadlog` | — | File path. |

Boolean properties take `true` or `false`, in any case, and default to `false`. Any other value
makes the command malformed ([Rules](#rules)).

The effects of `task.setvariable`, `task.logissue`, `task.complete`, `task.prependpath` and
`task.restart` are collected while the step runs and applied when it ends, from its last attempt
only. A step that is retried therefore keeps no variable, issue, `PATH` folder or restart of a
failed attempt.

## task.setvariable

Sets a variable for the following steps of the job. The message is the value.

| Property | Type | Default | Notes |
|---|---|---|---|
| `variable` | string | required | Variable name. |
| `isSecret` | boolean | `false` | Marks the value secret. It is masked from this line on, in its decoded and its escaped form, and is not mapped to environment variables (see [variables.md](variables.md#secret-variables)). A value other than `true` or `false` still masks the line, but the command is not applied. |
| `isOutput` | boolean | `false` | Makes it an output variable of this step, readable as `$(<step>.<variable>)` and from later jobs and stages. The step needs a `name`; without one the agent sets a plain variable and adds a warning. See [variables.md](variables.md#output-variables). |
| `isReadOnly` | boolean | `false` | Later steps cannot change the variable. |

The agent refuses, with a warning on the step, a variable the YAML marked `readonly: true`, one an
earlier step set with `isReadOnly=true`, and every predefined name (`Agent.`, `Build.`, `System.`
other than `System.Debug`, `Pipeline.`, `Environment.`, `Strategy.`, `resources.`). It also
refuses a name that maps to the same environment variable as one of these, such as
`BUILD_SOURCESDIRECTORY` for `Build.SourcesDirectory`
([variables.md](variables.md#environment-variable-mapping)).

A step that is not a plugin task, such as a script or a built-in task that prints a tool's
output, is refused two more things. It cannot change a secret variable that the pipeline or an
earlier step set; it may set its own new secret, and set it again in the same step. And it cannot
set a name that maps to an `MZ_` environment variable, which is the agent's. A plugin task may do
both, for example to renew a token.

```bash
echo "##mz[task.setvariable variable=packageName]MyApp.zip"
echo "##mz[task.setvariable variable=semver;isOutput=true]1.4.$BUILD_BUILDID"
echo "##mz[task.setvariable variable=dbPassword;isSecret=true]$GENERATED_PASSWORD"
echo "##mz[task.setvariable variable=region;isReadOnly=true]kul"
```

```powershell
Write-Host "##mz[task.setvariable variable=packageName]MyApp.zip"
Write-Host "##mz[task.setvariable variable=semver;isOutput=true]1.4.$env:BUILD_BUILDID"
Write-Host "##mz[task.setvariable variable=dbPassword;isSecret=true]$generatedPassword"
Write-Host "##mz[task.setvariable variable=region;isReadOnly=true]kul"
```

In YAML:

```yaml
steps:
  - bash: echo "##mz[task.setvariable variable=semver;isOutput=true]1.4.$(Build.BuildId)"
    name: calc
  - script: echo "Version $(calc.semver)"       # next step: visible
```

The new value is not visible to the step that set it, including that step's own `$(name)`
macros and environment.

## task.setsecret

Registers a value for masking. Every later occurrence in the log, including in this line, shows
as `***`. The message is the value. It does not create a variable.

```bash
token=$(./get-token.sh)
echo "##mz[task.setsecret]$token"
```

```powershell
$token = & ./get-token.ps1
Write-Host "##mz[task.setsecret]$token"
```

## task.logissue

Records an error or a warning on the step. Issues show in the run timeline. The message is the
issue text.

| Property | Type | Default | Notes |
|---|---|---|---|
| `type` | `error` \| `warning` | required | Issue severity. |
| `sourcepath` | string | — | File the issue refers to. |
| `linenumber` | number | — | Line in `sourcepath`. |
| `columnnumber` | number | — | Column in `sourcepath`. Accepted and checked, but not stored in v1. |
| `code` | string | — | Tool-specific code. |

```bash
echo "##mz[task.logissue type=error;sourcepath=src/app.ts;linenumber=42;columnnumber=7;code=TS2304]Cannot find name 'foo'"
echo "##mz[task.logissue type=warning]health check slow on $(hostname)"
exit 1
```

```powershell
Write-Host "##mz[task.logissue type=warning]Rolled back $AppName to $($latest.Name)"
Write-Host "##mz[task.logissue type=error;code=DEPLOY01]Site '$AppName' not found"
exit 1
```

Logging an error does not fail the step by itself. Exit with a non-zero code, or use
`task.complete result=Failed`.

## task.complete

Sets the result of the current step. The message is optional text.

| Property | Type | Default | Notes |
|---|---|---|---|
| `result` | `Succeeded` \| `SucceededWithIssues` \| `Failed` | `Succeeded` | Step result, in any case. Any other value makes the command malformed. |

```bash
if [ "$warnings" -gt 0 ]; then
  echo "##mz[task.complete result=SucceededWithIssues]$warnings warnings"
fi
```

```powershell
if ($warnings -gt 0) {
  Write-Host "##mz[task.complete result=SucceededWithIssues]$warnings warnings"
}
```

The step does not stop at the command; its process runs to its end. Then the reported result
replaces the one from the exit code and `failOnStderr`, so `result=Succeeded` after a failure makes
the step pass. The last `task.complete` of the step wins. A step timeout, a cancel or a stop
replaces both. `continueOnError` and `retryCountOnTaskFailure` then apply to the result as usual.

## task.prependpath

Prepends a folder to `PATH` for the following steps of the job. The message is the folder.

```bash
mkdir -p "$AGENT_TEMPDIRECTORY/bin"
cp ./tools/mytool "$AGENT_TEMPDIRECTORY/bin/"
echo "##mz[task.prependpath]$AGENT_TEMPDIRECTORY/bin"
```

```powershell
$bin = Join-Path $env:AGENT_TEMPDIRECTORY 'bin'
New-Item -ItemType Directory -Force $bin | Out-Null
Write-Host "##mz[task.prependpath]$bin"
```

## task.setprogress

Reports progress of a long step. The message is a short status text. The agent accepts the
command and ignores it: nothing shows progress yet.

| Property | Type | Default | Notes |
|---|---|---|---|
| `value` | number | — | Percent done, `0` to `100`. Not checked, since the command is ignored. |

```bash
echo "##mz[task.setprogress value=40]Uploaded 4 of 10 files"
```

```powershell
Write-Host "##mz[task.setprogress value=40]Uploaded 4 of 10 files"
```

## task.restart

Asks the agent to restart its machine once the job has ended. The message is written to the
agent's own log before the restart, masked; on Windows it is also the restart's comment in the
system event log. An empty message reads `Restart requested by the pipeline`. Since agent 1.0.11.

| Property | Type | Default | Notes |
|---|---|---|---|
| `delay` | number | `0` | Seconds, `0` to `3600`, that the agent waits after the job's result is sent before it restarts the machine. |
| `postDelay` | number | `0` | Seconds, `0` to `3600`, that the agent waits after it starts again before it takes a job. |

Only a plugin task step may restart the machine, such as `LinuxReboot`, `WinReboot`, or
`WinUpdates` with `reboot: true`. A script step, or a built-in task, that prints `task.restart`
fails with `task.restart: only a plugin task step can restart the machine`, and nothing is
restarted. A script may print text it did not write, such as a file from a pull request, and that
text must not restart the machine. To restart from your own code, write a plugin task
([plugin-sdk.md](plugin-sdk.md)) whose handler prints the command:

```bash
echo "##mz[task.restart delay=30;postDelay=60]Kernel update"
```

```powershell
Write-Host "##mz[task.restart delay=30;postDelay=60]Kernel update"
```

The restart never happens during the job. The rest of the job runs as usual; when it has ended and
its result and logs are sent, the agent takes no new job, waits `delay`, and restarts the machine.
So put the checks that need the restarted machine in a later job that runs on the same agent
([agents.md](agents.md#restarting-the-machine)). The last `task.restart` of the job wins.

The agent checks, when it reads the command, that it can restart its machine: on Linux it must run
as a systemd service, as root; on Windows as a service whose account holds the right to shut down
the system, such as LocalSystem. A step in a container cannot restart the machine. When the check
fails, or a property is not a whole number from `0` to `3600`, the step fails with an error that
starts `task.restart`, whatever `task.complete` or the exit code say, and nothing is restarted.
The agent does not restart the machine when the job failed, was canceled or its result could not be sent.

## task.uploadfile

Not supported yet: the agent ignores the command with a warning ([Rules](#rules)).

Uploads a file and attaches it to the step's log, so it can be downloaded with the logs. The
message is the file path. Storage location TBD.

```bash
echo "##mz[task.uploadfile]$BUILD_SOURCESDIRECTORY/test-output/report.html"
```

```powershell
Write-Host "##mz[task.uploadfile]$env:BUILD_SOURCESDIRECTORY\test-output\report.html"
```

## task.addattachment

Not supported yet: the agent ignores the command with a warning ([Rules](#rules)).

Uploads a file as a typed, named attachment of the run. The message is the file path.

| Property | Type | Default | Notes |
|---|---|---|---|
| `type` | string | required | Attachment type, chosen by you. |
| `name` | string | required | Attachment name. |

```bash
echo "##mz[task.addattachment type=sbom;name=orders-api]$BUILD_ARTIFACTSTAGINGDIRECTORY/sbom.json"
```

```powershell
Write-Host "##mz[task.addattachment type=sbom;name=orders-api]$env:BUILD_ARTIFACTSTAGINGDIRECTORY\sbom.json"
```

TBD: how attachments are listed and downloaded.

## task.uploadsummary

Not supported yet: the agent ignores the command with a warning ([Rules](#rules)).

Uploads a file shown on the run's summary page. The message is the file path. Format TBD
(Markdown proposed).

```bash
printf '## Deploy\n- version: %s\n' "$SEMVER" > summary.md
echo "##mz[task.uploadsummary]$PWD/summary.md"
```

```powershell
"## Deploy`n- version: $env:SEMVER" | Set-Content -Encoding utf8 summary.md
Write-Host "##mz[task.uploadsummary]$PWD\summary.md"
```

## artifact.upload

Not supported yet: the agent ignores the command with a warning ([Rules](#rules)).

Uploads a folder or file as a run artifact. The message is the path. It follows the same rules
as `ArtifactPublish@1`: artifacts are immutable, and a second upload with the same name in the
same run fails (see [artifacts-and-redeploy.md](artifacts-and-redeploy.md)).

| Property | Type | Default | Notes |
|---|---|---|---|
| `artifactname` | string | required | Artifact name. |

```bash
echo "##mz[artifact.upload artifactname=image-ref]$BUILD_ARTIFACTSTAGINGDIRECTORY/image.txt"
```

```powershell
Write-Host "##mz[artifact.upload artifactname=drop]$env:BUILD_ARTIFACTSTAGINGDIRECTORY\pkg"
```

## build.updatebuildnumber

Not supported yet: the agent ignores the command with a warning ([Rules](#rules)).

Changes the run number (`Build.BuildNumber`). The message is the new number.

```bash
echo "##mz[build.updatebuildnumber]1.4.$BUILD_BUILDID"
```

```powershell
Write-Host "##mz[build.updatebuildnumber]1.4.$env:BUILD_BUILDID"
```

TBD: whether later steps in the same job see the new value in `Build.BuildNumber`.

## build.addbuildtag

Not supported yet: the agent ignores the command with a warning ([Rules](#rules)).

Adds a tag to the run. The message is the tag. Not in v1: runs carry no tags, so a pipeline
resource's `tags` filter pins no run (TD-58,
[yaml-reference.md](yaml-reference.md#pipeline-resources)).

```bash
echo "##mz[build.addbuildtag]release-candidate"
```

```powershell
Write-Host "##mz[build.addbuildtag]release-candidate"
```

## build.uploadlog

Not supported yet: the agent ignores the command with a warning ([Rules](#rules)).

Uploads a file and adds it to the run's logs. The message is the file path.

```bash
echo "##mz[build.uploadlog]$BUILD_SOURCESDIRECTORY/logs/migrate.log"
```

```powershell
Write-Host "##mz[build.uploadlog]$env:BUILD_SOURCESDIRECTORY\logs\migrate.log"
```

## Formatting commands

Formatting commands change how a line is shown in the log viewer. They use `##[...]` without the
`mz` prefix and take no properties.

| Command | Effect |
|---|---|
| `##[group]<title>` | Starts a group named `<title>`. The web UI shows the title as a fold header and folds the lines up to the matching `##[endgroup]` ([Groups](#groups)). |
| `##[endgroup]` | Ends the current group. The web UI does not show the line. |
| `##[section]<text>` | Section header line. |
| `##[warning]<text>` | Line styled as a warning. |
| `##[error]<text>` | Line styled as an error. |
| `##[debug]<text>` | Debug line. Kept in the log only when `System.Debug` is `true`; otherwise the agent drops it. |
| `##[command]<text>` | Line styled as a command being run. |

```bash
echo "##[group]Restore packages"
npm ci
echo "##[endgroup]"
echo "##[section]Tests"
echo "##[warning]3 tests skipped"
echo "##[debug]cache key: $CACHE_KEY"
echo "##[command]npm test"
npm test
```

```powershell
Write-Host "##[group]Restore packages"
dotnet restore
Write-Host "##[endgroup]"
Write-Host "##[section]Tests"
Write-Host "##[error]Database not reachable"
```

The agent stores formatting lines as they are written; the web UI styles them. It also tints other lines that read as an error or a warning, such as `error CS0103: ...`, and drops terminal colour codes; the raw log keeps them. `##[warning]` and `##[error]` create no timeline issue: use `task.logissue` for that. A
`##[name]` that is not in the table, or one without its `]`, is malformed ([Rules](#rules)).

## Groups

The agent stores `##[group]` and `##[endgroup]` lines as they are written. The web UI folds them, one step at a time (since M14e):

- A group starts at a `##[group]<title>` line and ends at the matching `##[endgroup]`. The header shows the title and the number of lines inside, nested groups included. The `##[endgroup]` line itself is not shown.
- Groups nest up to 4 deep. A `##[group]` inside 4 open groups shows as a plain heading line and opens no group; its `##[endgroup]` still pairs with it.
- A group still open at the end of its step closes there. A group never reaches into the next step, and an `##[endgroup]` without a group is ignored.
- A group with more than 15 lines inside starts collapsed. A group with 15 or fewer starts open. Both groups of the `Initialize job` step start collapsed, whatever their size.
- While a step still runs, its newest group, and the groups around it, stay open, so the line being written is in view.
- The viewer can expand or collapse every group at once from the pane's menu. A search, and a link to a line (`#step=3&line=20`), open the groups around the line they go to.

Folding changes only how the viewer draws the log. The stored lines, the raw log download and the search by the server are the same with or without groups, and `##[group]` and `##[endgroup]` are still in the raw log.

```bash
echo "##[group]Restore packages"
npm ci
echo "##[endgroup]"
```

## Standard step output

Since M14e the agent writes the same frame around every job and step, so a log reads the same whatever the task, and a reader can find the setup, each step's command and result, and the totals (ADR 0026). The lines go through the same masked path as a script's own output and are never parsed as logging commands. The frame adds about 30 lines to a step, and the log limits do not change ([Rules](#rules), and [api/agent-protocol.md](api/agent-protocol.md#post-dispatchesidlogs)).

A job log is a list of steps. Step 0 and the last step belong to the agent: the job message has no step for them ([api/agent-protocol.md](api/agent-protocol.md#standard-records)).

| Step | Name | What it logs |
|---|---|---|
| `0` | `Initialize job` | Two groups, both collapsed in the viewer. `Job preparation`: the agent's name and id, its version, operating system and architecture, host name, work folder, the workspace folders the job created, the pool, the job and its instance, strategy and environment, the job and cancel timeouts, the agent's capability count, the demands the job matched when the server sends them, and `Run attempt` when the run was rerun. `Job preparation parameters`: the variables (a secret as `name: ***`), read-only variable names, the repositories with the pinned sha and ref, the connections as `name (kind)` and never their auth, the steps with their kind and condition, and the tasks with their versions |
| `1` to `steps` | The step's display name | The step's frame, below. In a container job step `1` is `Initialize containers` (since 2026-10-29): the frame around each `docker` command that starts the network, the pulls, the services and the containers ([agents.md](agents.md#container-jobs)) |
| `steps+1` | `Finalize job` | The temp folder emptied, the output variables the job set (a secret as `***`), `Issues: N errors, M warnings`, `Result` and `Duration` of the whole job |

`Job preparation parameters` lists at most 500 entries in all, taken across the variables, repositories, connections, steps and tasks in that order, then `  and N more`.

Each real step writes:

1. `##[section]Starting: <name>`.
2. For a task, `Task: <name>@<version>`. For an inline script, one `##[command]` line per script line, the first 20 and then `##[command]... and N more lines`. A script that declares a secret ([the rule](api/agent-protocol.md#standard-records)) is not printed: its line reads `##[command](the script declares a secret, so it is not shown)`.
3. The task's own output.
4. `##[section]Finishing: <name>`, then `Result: <result>`, `Exit code: <n>` for a script task only, and `Duration: <time>`.

A task adds statistics between the first and the last block, as `Label: value` lines. They state only what the agent measured:

| Task | Lines |
|---|---|
| Publish an artifact | `Artifact`, `Path`, `Files processed`, `Size before packing`, `Size after packing`, `Compression saved`, `SHA-256`, `Upload attempts`, `Upload duration` and `Average rate`. For an archive of 8 MiB or more, `Upload progress: N% (x of y)` at each 10 percent, at most 12 lines an attempt. There are no chunk or deduplication figures: the upload is one request |
| Download an artifact | `Artifact`, `Run`, `Files extracted`, `Size`, `SHA-256 verified` and `Download duration` |
| Checkout | `Destination` (the folder the code goes into), `Ref`, `Fetch depth`, the `##[command]` git lines, and `HEAD is now at <short sha> <subject>`. The access token travels in an environment header, so it is never in a command line |
| Cache | `Cache hit` (`exact`, `restore key` or `miss`), `Matched key`, `Size`, `Files`, and `Restore duration` or `Save duration` |
| HTTP request | `Request: <METHOD> <url>` with the query shown as `?***` and any password in the address hidden, `Status` and `Request duration` |
| Docker and IIS | The command lines as `##[command]` lines, and the task's own output |

A step that is skipped has no lines. The record still shows its kind, so the step list keeps its place.

Sample, as the viewer lists it (the `---` lines mark the steps and are not log lines):

```text
--- 0 Initialize job
##[group]Job preparation
Agent: build-02 (id 7)
Agent version: 1.0.0
Operating system: linux amd64
Pool: linux
Job: Deploy (IIS production)
Job timeout: 60 minutes
##[endgroup]
##[group]Job preparation parameters
Variables:
  Build.BuildId: 1234
  deployKey: ***
Steps:
  1 task Validate Parameters: succeeded()
  2 task Download artifacts: succeeded()
  3 task Deploy: succeeded()
##[endgroup]
--- 1 Validate Parameters
##[section]Starting: Validate Parameters
Task: CommandLine@1.0.0
##[command]test -n "$(appName)"
##[section]Finishing: Validate Parameters
Result: Succeeded
Exit code: 0
Duration: 3ms
--- 2 Download artifacts
##[section]Starting: Download artifacts
Task: ArtifactDownload@1.0.0
Artifact: drop
Run: 1234
Files extracted: 2
Size: 48213377 bytes (46.0 MiB)
SHA-256 verified: 5f1c0d…e9
Download duration: 1.2s
##[section]Finishing: Download artifacts
Result: Succeeded
Duration: 1.3s
--- 3 Deploy
##[section]Starting: Deploy
Task: CommandLine@1.0.0
##[command]echo "deploying"
##[group]Copy files
Copying 2 files
##[endgroup]
##[section]Finishing: Deploy
Result: Succeeded
Exit code: 0
Duration: 2m22.4s
--- 4 Finalize job
Temp folder emptied: /srv/ci/work/_temp
Issues: 0 errors, 0 warnings
Result: Succeeded
Duration: 2m25.1s
```

The viewer also offers the task's resolved inputs for each step (`inputs` on the record, masked, secrets as `***`), a search, a raw log download and a link to any line. They are described in [web-ui.md](web-ui.md#6-run).

## Rules

- **One line.** A command ends at the end of its line. Encode line breaks as `%0D` / `%0A`.
- **32 KiB per line.** The agent cuts a longer line, with room for a secret across the cut. A
  `task.setvariable` or `task.setsecret` line it cut is not applied: the step gets the error `the
  logging command <name> was longer than 32 KiB and was not applied`, and a secret value is still
  masked up to the cut. Pass a larger value through a file.
- **UTF-8.** Commands and messages are read as UTF-8.
- **Not visible to the setter.** A variable set by `task.setvariable` is visible from the next
  step on. The setting step's macros and environment were already built.
- **Secrets are masked immediately.** `isSecret=true` and `task.setsecret` take effect at once:
  the agent parses the command before it masks the line, so even the line that carries the value
  shows `***`, whether the value is printed decoded or escaped. The server masks logs a second
  time before storing them ([security.md](security.md#5-masking-pass-2-server)).
- **Payloads are masked.** The whole command line is masked before it is logged, and the
  message, `sourcepath` and `code` of `task.logissue` are masked before they reach the timeline,
  and output variables are masked before they are sent with the job's result.
- **Order on the agent.** Output is read line by line, parsed for commands, masked, then sent to
  the server in batches.
- **Commands stay in the log.** A command line is logged like any other line, masked.
- **Text you print is read too.** The agent reads every line a step prints, also text the step only
  passes on, such as a commit message, a web response or a file from a pull request. A line in that
  text can set a variable, add a folder to `PATH`, or set the step's result. Do not print text you
  do not trust at the start of a line: add a prefix that is not a space, for example
  `sed 's/^/| /' notes.txt`, because spaces before `##mz[` are allowed. In a step that is not a
  plugin task, such text can never restart the machine, change a secret or a read-only variable,
  or set an `MZ_` name
  ([task.setvariable](#tasksetvariable), [task.restart](#taskrestart)).
- **Unsupported commands.** `task.uploadfile`, `task.addattachment`, `task.uploadsummary`,
  `artifact.upload`, `build.updatebuildnumber`, `build.addbuildtag` and `build.uploadlog` are
  ignored. The step gets the warning `the logging command <name> is not supported yet, so it was
  ignored`, once per command.
- **Unknown or malformed commands.** A line that starts with `##mz[` or `##[` but names an unknown
  command, has no closing `]`, has a property without `=`, or breaks a property rule is not
  applied and stays in the log as text. The step gets one warning `a logging command could not be
  read and stays in the log as text: <reason>` for the first such line. The step does not fail,
  except for a malformed `task.restart`, which fails it ([task.restart](#taskrestart)).
  A malformed `task.setvariable` line with an `isSecret` other than `false` still masks its
  value, and so does a line too broken to name its command that mentions `task.setvariable` and
  `isSecret`.

Plugin tasks (built after v1) emit the same commands through the task SDK (`setVariable`, `setSecret`,
`logIssue`, `setResult`); see [plugin-sdk.md](plugin-sdk.md).
