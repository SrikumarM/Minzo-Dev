# ConfigTransform@1

> Status: design specification (Phase A). Not implemented yet.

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

None.

## Behaviour

1. Resolve `folderPath`. Whether a wildcard may match more than one package or folder: TBD.
   When it is a zip, the task extracts it to a temporary folder, works there, and zips the result back to
   the original path. Details of the repack, such as entry order and timestamps: TBD.
2. XML transforms run first, when `enableXmlTransform: true`:
   1. Each line of `xmlTransformationRules` has the form
      `-transform <pattern> -xml <pattern>`, with an optional `-result <path>`. The default
      pairs every `*.Release.config` with the `*.config` of the same base name
      (`web.Release.config` applies to `web.config`). Other pairing rules: TBD.
   2. The engine applies each transform file to its target file and saves the result.
3. Variable substitution runs second, in the files that match `jsonTargetFiles` and
   `xmlTargetFiles`:
   - JSON: a variable whose name is a dotted key path replaces that key's value. For example,
     `Data.DefaultConnection.ConnectionString` sets the `ConnectionString` key inside
     `Data.DefaultConnection`. New keys are never added. Only existing keys change.
   - XML: a variable replaces the value of an entry whose `key` or `name` equals the variable
     name, in the `appSettings`, `applicationSettings` and `connectionStrings` sections of
     config files, and in `parameters.xml`.
   - Only variables that the pipeline defines are used. Predefined system variables are never
     substituted. The exact list of excluded prefixes: TBD.
   - Whether secret variables are substituted: TBD.
4. With `errorOnInvalidSubstitution: true`, an empty target file or a substitution that
   cannot be applied fails the task. With `false`, the task logs a warning and continues.
5. The task fails on a file that cannot be parsed, a transform that cannot be applied, or a
   forbidden operation (see `xdt:Import` below).

### XDT operations

A transform file marks elements with `xdt:Transform` and, when needed, `xdt:Locator`.

| `xdt:Transform` | Effect on the target document |
|---|---|
| `Replace` | Replaces the matched element with the element from the transform file. |
| `Insert` | Adds the element as the last child of the matched parent. |
| `InsertBefore(<xpath>)` | Adds the element just before the element that the XPath selects. |
| `InsertAfter(<xpath>)` | Adds the element just after the element that the XPath selects. |
| `Remove` | Removes the first matched element. |
| `RemoveAll` | Removes every matched element. |
| `SetAttributes(<names>)` | Copies the listed attributes from the transform element onto the matched element. With no list, it copies all of them. |
| `RemoveAttributes(<names>)` | Removes the listed attributes from the matched element. |

| `xdt:Locator` | How it selects target elements |
|---|---|
| `Match(<attributes>)` | Elements whose listed attribute values equal those in the transform element. |
| `Condition(<predicate>)` | Elements that satisfy an XPath predicate. |
| `XPath(<expression>)` | Elements that an absolute XPath expression selects. |

`xdt:Import` loads external transform code, so the task rejects it. It is allowed only when
`CI_ALLOW_UNSAFE_XDT=true`. Where that setting is configured, and what the Go engine then does
with an import: TBD.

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
