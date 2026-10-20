# Logging commands

> Status: design specification (Phase A). Not implemented yet.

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
- [task.uploadfile](#taskuploadfile)
- [task.addattachment](#taskaddattachment)
- [task.uploadsummary](#taskuploadsummary)
- [artifact.upload](#artifactupload)
- [build.updatebuildnumber](#buildupdatebuildnumber)
- [build.addbuildtag](#buildaddbuildtag)
- [build.uploadlog](#builduploadlog)
- [Formatting commands](#formatting-commands)
- [Rules](#rules)

## Syntax

```text
##ci[area.action key=value;key=value]message
```

| Part | Meaning |
|---|---|
| `##ci[` | Fixed prefix. |
| `area.action` | The command, for example `task.setvariable`. |
| `key=value;...` | Properties, separated by `;`. Optional. A space separates them from `area.action`. |
| `]` | End of the command header. |
| `message` | The rest of the line. Its meaning depends on the command. |

The agent scans every line a step writes to stdout and stderr. Print commands to **stdout**: a
step with `failOnStderr: true` fails on any stderr output.

```bash
echo "##ci[task.setvariable variable=color]blue"
```

```powershell
Write-Host "##ci[task.setvariable variable=color]blue"
```

TBD: whether `area.action` and property names are case-insensitive, and whether leading
whitespace before `##ci[` is accepted.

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

The agent decodes these sequences in property values and in the message. `;` and `]` must be
escaped inside property values. CR and LF must be escaped everywhere. Always escape `%` first,
so that a literal `%3B` in your text survives.

Bash helper:

```bash
ci_escape() {
  local s=$1
  s=${s//"%"/"%25"}
  s=${s//";"/"%3B"}
  s=${s//$'\r'/"%0D"}
  s=${s//$'\n'/"%0A"}
  s=${s//"]"/"%5D"}
  printf '%s' "$s"
}

notes=$'line one\nline two; with [brackets]'
echo "##ci[task.setvariable variable=releaseNotes]$(ci_escape "$notes")"
```

PowerShell helper:

```powershell
function ConvertTo-CiEscaped([string] $Value) {
  $Value.Replace('%', '%25').Replace(';', '%3B').Replace("`r", '%0D').Replace("`n", '%0A').Replace(']', '%5D')
}

$notes = "line one`nline two; with [brackets]"
Write-Host "##ci[task.setvariable variable=releaseNotes]$(ConvertTo-CiEscaped $notes)"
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
| `task.uploadfile` | — | File path. |
| `task.addattachment` | `type`, `name` | File path. |
| `task.uploadsummary` | — | File path. |
| `artifact.upload` | `artifactname` | Folder or file path. |
| `build.updatebuildnumber` | — | New run number. |
| `build.addbuildtag` | — | Tag. |
| `build.uploadlog` | — | File path. |

Boolean properties take `true` or `false` and default to `false`.

## task.setvariable

Sets a variable for the following steps of the job. The message is the value.

| Property | Type | Default | Notes |
|---|---|---|---|
| `variable` | string | required | Variable name. |
| `isSecret` | boolean | `false` | Marks the value secret. It is masked from this line on and is not mapped to environment variables (see [variables.md](variables.md#secret-variables)). |
| `isOutput` | boolean | `false` | Makes it an output variable of this step, readable as `$(<step>.<variable>)` and from later jobs and stages. The step needs a `name`. See [variables.md](variables.md#output-variables). |
| `isReadOnly` | boolean | `false` | Later steps cannot change the variable. |

```bash
echo "##ci[task.setvariable variable=packageName]MyApp.zip"
echo "##ci[task.setvariable variable=semver;isOutput=true]1.4.$BUILD_BUILDID"
echo "##ci[task.setvariable variable=dbPassword;isSecret=true]$GENERATED_PASSWORD"
echo "##ci[task.setvariable variable=region;isReadOnly=true]kul"
```

```powershell
Write-Host "##ci[task.setvariable variable=packageName]MyApp.zip"
Write-Host "##ci[task.setvariable variable=semver;isOutput=true]1.4.$env:BUILD_BUILDID"
Write-Host "##ci[task.setvariable variable=dbPassword;isSecret=true]$generatedPassword"
Write-Host "##ci[task.setvariable variable=region;isReadOnly=true]kul"
```

In YAML:

```yaml
steps:
  - bash: echo "##ci[task.setvariable variable=semver;isOutput=true]1.4.$(Build.BuildId)"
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
echo "##ci[task.setsecret]$token"
```

```powershell
$token = & ./get-token.ps1
Write-Host "##ci[task.setsecret]$token"
```

## task.logissue

Records an error or a warning on the step. Issues show in the run timeline. The message is the
issue text.

| Property | Type | Default | Notes |
|---|---|---|---|
| `type` | `error` \| `warning` | required | Issue severity. |
| `sourcepath` | string | — | File the issue refers to. |
| `linenumber` | number | — | Line in `sourcepath`. |
| `columnnumber` | number | — | Column in `sourcepath`. |
| `code` | string | — | Tool-specific code. |

```bash
echo "##ci[task.logissue type=error;sourcepath=src/app.ts;linenumber=42;columnnumber=7;code=TS2304]Cannot find name 'foo'"
echo "##ci[task.logissue type=warning]health check slow on $(hostname)"
exit 1
```

```powershell
Write-Host "##ci[task.logissue type=warning]Rolled back $AppName to $($latest.Name)"
Write-Host "##ci[task.logissue type=error;code=DEPLOY01]Site '$AppName' not found"
exit 1
```

Logging an error does not fail the step by itself. Exit with a non-zero code, or use
`task.complete result=Failed`.

## task.complete

Sets the result of the current step. The message is optional text.

| Property | Type | Default | Notes |
|---|---|---|---|
| `result` | `Succeeded` \| `SucceededWithIssues` \| `Failed` | TBD | Step result. |

```bash
if [ "$warnings" -gt 0 ]; then
  echo "##ci[task.complete result=SucceededWithIssues]$warnings warnings"
fi
```

```powershell
if ($warnings -gt 0) {
  Write-Host "##ci[task.complete result=SucceededWithIssues]$warnings warnings"
}
```

TBD: whether the step stops right after the command, and how the reported result combines with
the process exit code.

## task.prependpath

Prepends a folder to `PATH` for the following steps of the job. The message is the folder.

```bash
mkdir -p "$AGENT_TEMPDIRECTORY/bin"
cp ./tools/mytool "$AGENT_TEMPDIRECTORY/bin/"
echo "##ci[task.prependpath]$AGENT_TEMPDIRECTORY/bin"
```

```powershell
$bin = Join-Path $env:AGENT_TEMPDIRECTORY 'bin'
New-Item -ItemType Directory -Force $bin | Out-Null
Write-Host "##ci[task.prependpath]$bin"
```

## task.setprogress

Reports progress of a long step. The message is a short status text.

| Property | Type | Default | Notes |
|---|---|---|---|
| `value` | number | required | Percent done, `0` to `100`. |

```bash
echo "##ci[task.setprogress value=40]Uploaded 4 of 10 files"
```

```powershell
Write-Host "##ci[task.setprogress value=40]Uploaded 4 of 10 files"
```

## task.uploadfile

Uploads a file and attaches it to the step's log, so it can be downloaded with the logs. The
message is the file path. Storage location TBD.

```bash
echo "##ci[task.uploadfile]$BUILD_SOURCESDIRECTORY/test-output/report.html"
```

```powershell
Write-Host "##ci[task.uploadfile]$env:BUILD_SOURCESDIRECTORY\test-output\report.html"
```

## task.addattachment

Uploads a file as a typed, named attachment of the run. The message is the file path.

| Property | Type | Default | Notes |
|---|---|---|---|
| `type` | string | required | Attachment type, chosen by you. |
| `name` | string | required | Attachment name. |

```bash
echo "##ci[task.addattachment type=sbom;name=orders-api]$BUILD_ARTIFACTSTAGINGDIRECTORY/sbom.json"
```

```powershell
Write-Host "##ci[task.addattachment type=sbom;name=orders-api]$env:BUILD_ARTIFACTSTAGINGDIRECTORY\sbom.json"
```

TBD: how attachments are listed and downloaded.

## task.uploadsummary

Uploads a file shown on the run's summary page. The message is the file path. Format TBD
(Markdown proposed).

```bash
printf '## Deploy\n- version: %s\n' "$SEMVER" > summary.md
echo "##ci[task.uploadsummary]$PWD/summary.md"
```

```powershell
"## Deploy`n- version: $env:SEMVER" | Set-Content -Encoding utf8 summary.md
Write-Host "##ci[task.uploadsummary]$PWD\summary.md"
```

## artifact.upload

Uploads a folder or file as a run artifact. The message is the path. It follows the same rules
as `PublishArtifact@1`: artifacts are immutable, and a second upload with the same name in the
same run fails (see [artifacts-and-redeploy.md](artifacts-and-redeploy.md)).

| Property | Type | Default | Notes |
|---|---|---|---|
| `artifactname` | string | required | Artifact name. |

```bash
echo "##ci[artifact.upload artifactname=image-ref]$BUILD_ARTIFACTSTAGINGDIRECTORY/image.txt"
```

```powershell
Write-Host "##ci[artifact.upload artifactname=drop]$env:BUILD_ARTIFACTSTAGINGDIRECTORY\pkg"
```

## build.updatebuildnumber

Changes the run number (`Build.BuildNumber`). The message is the new number.

```bash
echo "##ci[build.updatebuildnumber]1.4.$BUILD_BUILDID"
```

```powershell
Write-Host "##ci[build.updatebuildnumber]1.4.$env:BUILD_BUILDID"
```

TBD: whether later steps in the same job see the new value in `Build.BuildNumber`.

## build.addbuildtag

Adds a tag to the run. The message is the tag. Pipeline resources can filter on run tags
(see [yaml-reference.md](yaml-reference.md#pipeline-resources)).

```bash
echo "##ci[build.addbuildtag]release-candidate"
```

```powershell
Write-Host "##ci[build.addbuildtag]release-candidate"
```

## build.uploadlog

Uploads a file and adds it to the run's logs. The message is the file path.

```bash
echo "##ci[build.uploadlog]$BUILD_SOURCESDIRECTORY/logs/migrate.log"
```

```powershell
Write-Host "##ci[build.uploadlog]$env:BUILD_SOURCESDIRECTORY\logs\migrate.log"
```

## Formatting commands

Formatting commands change how a line is shown in the log viewer. They use `##[...]` without the
`ci` prefix and take no properties.

| Command | Effect |
|---|---|
| `##[group]<title>` | Starts a collapsible group named `<title>`. |
| `##[endgroup]` | Ends the current group. |
| `##[section]<text>` | Section header line. |
| `##[warning]<text>` | Line styled as a warning. |
| `##[error]<text>` | Line styled as an error. |
| `##[debug]<text>` | Debug line. Shown when `System.Debug` is `true` (TBD: confirm). |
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

TBD: nested groups, and whether `##[warning]` and `##[error]` also create timeline issues. Use
`task.logissue` to be sure an issue is recorded.

## Rules

- **One line.** A command ends at the end of its line. Encode line breaks as `%0D` / `%0A`.
- **UTF-8.** Commands and messages are read as UTF-8.
- **Not visible to the setter.** A variable set by `task.setvariable` is visible from the next
  step on. The setting step's macros and environment were already built.
- **Secrets are masked immediately.** `isSecret=true` and `task.setsecret` take effect at once:
  the agent parses the command before it masks the line, so even the line that carries the value
  shows `***`. The server masks logs a second time before storing them.
- **Order on the agent.** Output is read line by line, parsed for commands, masked, then sent to
  the server in batches.
- **Unknown or malformed commands.** Behaviour TBD.

Plugin tasks emit the same commands through the task SDK (`setVariable`, `setSecret`,
`logIssue`, `setResult`); see [plugin-sdk.md](plugin-sdk.md).
