# SPDX-License-Identifier: Apache-2.0
#
# TaskSdk: the PowerShell SDK of plugin tasks (docs/plugin-sdk.md, ADR 0029). The agent ships it
# and puts its folder first on PSModulePath, so a bundle runs Import-Module TaskSdk. It has the
# surface of the Node SDK: it reads the environment contract and writes ##mz[...] logging commands.

# Secrets reach the process as MZ_SECRET_<NAME>. They are captured and deleted on import, so a
# child process the task starts does not inherit them.
$script:Secrets = @{}
foreach ($item in @(Get-ChildItem Env: | Where-Object { $_.Name -like 'MZ_SECRET_*' })) {
    $script:Secrets[$item.Name.Substring('MZ_SECRET_'.Length).ToUpperInvariant()] = $item.Value
    Remove-Item -LiteralPath ('Env:' + $item.Name)
}

# The environment form of a name: upper case, every other character than A-Z, 0-9 and _ as _.
function ConvertTo-TaskEnvKey([string]$Name) {
    return ($Name.ToUpperInvariant() -replace '[^A-Z0-9_]', '_')
}

# Encodes a property value or message for a logging command; % goes first.
function ConvertTo-TaskEscaped([string]$Value) {
    return $Value.Replace('%', '%25').Replace(';', '%3B').Replace("`r", '%0D').Replace("`n", '%0A').Replace(']', '%5D')
}

# Writes one logging command; empty properties are left out.
function Write-TaskCommand([string]$Command, [System.Collections.Specialized.OrderedDictionary]$Properties, [string]$Message) {
    $list = @()
    foreach ($key in $Properties.Keys) {
        $value = $Properties[$key]
        if ($null -ne $value -and "$value" -ne '') { $list += "$key=$(ConvertTo-TaskEscaped "$value")" }
    }
    $head = $Command
    if ($list.Count -gt 0) { $head += ' ' + ($list -join ';') }
    [Console]::Out.WriteLine("##mz[$head]$(ConvertTo-TaskEscaped $Message)")
}

function Get-TaskInput {
    param([Parameter(Mandatory)][string]$Name, [switch]$Required)
    $value = [Environment]::GetEnvironmentVariable('INPUT_' + (ConvertTo-TaskEnvKey $Name))
    if ([string]::IsNullOrEmpty($value)) {
        if ($Required) { throw "the input $Name is required" }
        return $null
    }
    return $value
}

function Get-TaskBoolInput {
    param([Parameter(Mandatory)][string]$Name, [switch]$Required)
    $value = Get-TaskInput -Name $Name -Required:$Required
    return ($null -ne $value -and $value.Trim() -eq 'true')
}

# Resolves a relative path against the working directory, System.DefaultWorkingDirectory.
function Get-TaskPathInput {
    param([Parameter(Mandatory)][string]$Name, [switch]$Required)
    $value = Get-TaskInput -Name $Name -Required:$Required
    if ($null -eq $value) { return $null }
    return [System.IO.Path]::GetFullPath((Join-Path (Get-Location).ProviderPath $value))
}

function Get-TaskVariable {
    param([Parameter(Mandatory)][string]$Name)
    $key = ConvertTo-TaskEnvKey $Name
    if ($script:Secrets.ContainsKey($key)) { return $script:Secrets[$key] }
    return [Environment]::GetEnvironmentVariable('MZ_VAR_' + $key)
}

function Set-TaskVariable {
    param([Parameter(Mandatory)][string]$Name, [AllowEmptyString()][string]$Value = '', [switch]$Secret, [switch]$Output)
    $props = [ordered]@{ variable = $Name; isSecret = "$([bool]$Secret)".ToLowerInvariant(); isOutput = "$([bool]$Output)".ToLowerInvariant() }
    Write-TaskCommand 'task.setvariable' $props $Value
}

function Set-TaskSecret {
    param([Parameter(Mandatory)][string]$Value)
    Write-TaskCommand 'task.setsecret' ([ordered]@{}) $Value
}

# Reads the connection a connection:<kind> input names: Url, Scheme, and Auth (secret values) and
# Data (the others) keyed by the lower-cased field name, such as Auth.token and Data.username.
function Get-TaskConnection {
    param([Parameter(Mandatory)][Alias('Input')][string]$InputName)
    $prefix = "MZ_CONNECTION_$(ConvertTo-TaskEnvKey $InputName)_"
    $url = [Environment]::GetEnvironmentVariable($prefix + 'URL')
    if ($null -eq $url) { throw "the input $InputName names no connection this step received" }
    $conn = [pscustomobject]@{ Url = $url; Scheme = "$([Environment]::GetEnvironmentVariable($prefix + 'SCHEME'))"; Auth = @{}; Data = @{} }
    foreach ($item in @(Get-ChildItem Env: | Where-Object { $_.Name.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase) })) {
        $rest = $item.Name.Substring($prefix.Length).ToUpperInvariant()
        if ($rest.StartsWith('AUTH_')) { $conn.Auth[$rest.Substring(5).ToLowerInvariant()] = $item.Value }
        elseif ($rest.StartsWith('DATA_')) { $conn.Data[$rest.Substring(5).ToLowerInvariant()] = $item.Value }
    }
    return $conn
}

function Write-TaskIssue {
    param(
        [Parameter(Mandatory)][ValidateSet('error', 'warning')][string]$Type,
        [Parameter(Mandatory)][string]$Message,
        [string]$SourcePath, [int]$LineNumber, [int]$ColumnNumber, [string]$Code
    )
    $props = [ordered]@{ type = $Type; sourcepath = $SourcePath; linenumber = $null; columnnumber = $null; code = $Code }
    if ($LineNumber -gt 0) { $props.linenumber = $LineNumber }
    if ($ColumnNumber -gt 0) { $props.columnnumber = $ColumnNumber }
    Write-TaskCommand 'task.logissue' $props $Message
}

# Reports the step's result. A process that exits non-zero fails the step whatever result it set.
function Set-TaskResult {
    param([Parameter(Mandatory)][ValidateSet('Succeeded', 'SucceededWithIssues', 'Failed')][string]$Result, [string]$Message = '')
    Write-TaskCommand 'task.complete' ([ordered]@{ result = $Result }) $Message
}

function Find-TaskTool {
    param([Parameter(Mandatory)][string]$Name, [switch]$Required)
    $found = Get-Command -Name $Name -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($found) { return $found.Source }
    if ($Required) { throw "the tool $Name is not on PATH" }
    return $null
}

Export-ModuleMember -Function Get-TaskInput, Get-TaskBoolInput, Get-TaskPathInput, Get-TaskVariable, Set-TaskVariable,
    Set-TaskSecret, Get-TaskConnection, Write-TaskIssue, Set-TaskResult, Find-TaskTool
