# ConfigTransform@1

> Status: implemented in milestone M12. XPath in locators is limited to a subset
> (TD-71).

> Tier: T1. Implemented in v1.

## Purpose

Writes pipeline variable values into JSON and XML config files, and applies XDT transform files
to XML configs. The XDT engine is written in Go, so the task works the same on Linux and
Windows agents.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows. XML transforms run on both, because the engine is pure Go. |
| Automatic demands | None. The task is built into the agent. |
| Pool | Agent pools. Not available in `pool: server`. |

`IISSiteDeploy@1` uses the same engine for its transform and substitution inputs.

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `folderPath` | — | filePath | `$(System.DefaultWorkingDirectory)/**/*.zip` | A folder or a `.zip` file. Wildcards are allowed. | Yes | Package or folder that holds the target files. |
| `enableXmlTransform` | — | boolean | `true` | `true`, `false` | No | Apply XDT transform files before variable substitution. |
| `xmlTransformationRules` | — | multiLine | `-transform **\*.Release.config -xml **\*.config` | One rule per line: `-transform <transform file> -xml <config file> [-result <output file>]` | No. Shown when `enableXmlTransform` = `true`. | Which transform file applies to which config file. Without `-result`, the transformed output replaces the config file. |
| `jsonTargetFiles` | — | multiLine | — | File patterns, one per line, relative to `folderPath` | No | JSON files to substitute variables into. |
| `xmlTargetFiles` | — | multiLine | — | File patterns, one per line, relative to `folderPath` | No | XML files to substitute variables into. |
| `errorOnInvalidSubstitution` | — | boolean | `false` | `true`, `false` | No | Fail the task when a target file is empty or a substitution cannot be applied. |

## Outputs

| Output | Description |
|---|---|
| `changed` | *Extension.* `true` when the task changed the content of a file or a zip, otherwise `false`. Read it as `$(<stepName>.changed)`. |

## Behaviour

1. Resolve `folderPath`. A wildcard may match several folders and zips, and the task processes
   each in sorted path order. When nothing matches, the task fails. A zip is extracted to a
   temporary folder and the task works there. Only when a file in it changed is the zip
   written back to its path: entries keep their order and their timestamps, a changed entry
   is compressed again, and a file a `-result` rule created is added at the end. A file that
   is neither a folder nor a zip fails the task.
2. XML transforms run first, when `enableXmlTransform: true`:
   1. Each line of `xmlTransformationRules` has the form
      `-transform <pattern> -xml <pattern>`, with an optional `-result <path>`. Patterns are
      relative to the folder. Each transform file `<name>.<x>.<ext>` that the `-transform`
      pattern matches pairs with the file `<name>.<ext>` in the same folder, when the `-xml`
      pattern matches that file. So the default pairs `web.Release.config` with `web.config`
      and `app.Release.config` with `app.config`. A transform with no partner is skipped.
   2. The engine applies each transform file to its config file and writes the result to
      `-result` when the rule gives one (relative to the folder, or absolute), else over the
      config file.
3. Variable substitution runs second, in the files that match `jsonTargetFiles` and
   `xmlTargetFiles`:
   - JSON: a variable whose name is a dotted key path replaces that key's value. For example,
     `Data.DefaultConnection.ConnectionString` sets the `ConnectionString` key inside
     `Data.DefaultConnection`; an array item takes its index, as in `Servers.0.Host`. New keys
     are never added. Only existing keys change. A string value stays a string; a number,
     `true`, `false` or `null` value takes the variable as written when it is one of those
     too, and becomes a string otherwise. Every other byte of the file, key order and
     indentation included, stays as it was.
   - XML: a variable replaces the value of an entry whose `key` or `name` equals the variable
     name: the `value` of an `appSettings` `add`, the `connectionString` of a
     `connectionStrings` `add`, the `value` element of an `applicationSettings` `setting`, and
     the `defaultValue` of a `parameter` in a file named `parameters.xml`.
   - Variable names match case-insensitively. Only variables that the pipeline defines are
     used. Predefined variables, whose names start with `Agent.`, `Build.`, `System.`,
     `Pipeline.`, `Environment.`, `Strategy.`, `Resources.` or `Task.`, are never substituted.
   - Secret variables are substituted. The log names the variables a file received, never a
     value, and no file content reaches the log.
   - A file keeps its UTF-8 byte order mark and its CRLF line endings.
4. A file is written only when its new content differs from what is there; otherwise the file
   and its modification time are left alone. When a substitution puts back what a transform
   changed in the same run, as a second run over the same files does when a variable sets a
   value the transform also sets, the file gets its modification time back and does not
   count as changed.
5. With `errorOnInvalidSubstitution: true`, an empty target file or a variable that names a
   JSON object or array fails the task. With `false`, the task logs a warning and continues.
6. The task fails on a file that cannot be parsed, a transform that cannot be applied, or a
   construct the engine does not support (see below). A `Replace`, `Remove`, `SetAttributes`
   or other operation that finds no element logs a warning; `RemoveAll` with no match is
   silent.

### XDT operations

A transform file marks elements with `xdt:Transform` and, when needed, `xdt:Locator`.

| `xdt:Transform` | Effect on the target document |
|---|---|
| `Replace` | Replaces the first matched element with the element from the transform file. |
| `Insert` | Adds the element as the last child of the matched parent. |
| `InsertBefore(<xpath>)` | Adds the element just before the element that the XPath selects. |
| `InsertAfter(<xpath>)` | Adds the element just after the element that the XPath selects. |
| `Remove` | Removes the first matched element. |
| `RemoveAll` | Removes every matched element. |
| `SetAttributes(<names>)` | Copies the listed attributes from the transform element onto every matched element. With no list, it copies all of them. |
| `RemoveAttributes(<names>)` | Removes the listed attributes from every matched element. |

| `xdt:Locator` | How it selects target elements |
|---|---|
| `Match(<attributes>)` | Elements whose listed attribute values equal those in the transform element. |
| `Condition(<predicate>)` | Elements at the transform element's own path that satisfy an XPath predicate. |
| `XPath(<expression>)` | Elements that an absolute XPath expression selects. |

XPath in `Condition`, `XPath`, `InsertBefore` and `InsertAfter` is limited to a subset: child
steps (`name`, `*`, `.`, `..`) with the predicates `[@a='v']`, `[@a]` and `[n]`, joined by
`and` or `or`. Anything else, such as another axis or a function, fails the task naming the
construct (TD-71).

`xdt:Import` loads external transform code, so the task always refuses it and fails naming
`xdt:Import`. An `xdt:` attribute other than `Transform` and `Locator` fails the task the same
way.

## Examples

Substitute variables into `appsettings.json` inside a downloaded package:

```yaml
variables:
  - group: orders-api-production     # library group holding the real values
steps:
  - task: ConfigTransform@1
    displayName: Apply production settings
    inputs:
      folderPath: $(Pipeline.Workspace)/drop/site
      enableXmlTransform: false
      jsonTargetFiles: '**/appsettings.json'
      errorOnInvalidSubstitution: true
```

Apply release transforms to the configs inside a zip:

```yaml
steps:
  - task: ConfigTransform@1
    inputs:
      folderPath: $(Pipeline.Workspace)/drop/MyProdDotNetApp.zip
      enableXmlTransform: true
      xmlTransformationRules: |
        -transform **\*.Release.config -xml **\*.config
      xmlTargetFiles: '**\web.config'
```

A transform file, `web.Release.config`, that uses several operations. Bind the `xdt` prefix to
the standard XDT namespace URI that existing transform files use; it is shown here as
`XDT-NAMESPACE-URI`.

```xml
<configuration xmlns:xdt="XDT-NAMESPACE-URI">
  <appSettings>
    <add key="Environment" value="Production"
         xdt:Transform="SetAttributes(value)" xdt:Locator="Match(key)" />
    <add key="FeatureFlags:Beta" xdt:Transform="Remove" xdt:Locator="Match(key)" />
  </appSettings>
  <system.web>
    <compilation xdt:Transform="RemoveAttributes(debug)" />
    <customErrors mode="On" xdt:Transform="Insert" />
  </system.web>
</configuration>
```

## Migrating

See [task-map](../migration/task-map.md).
