// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/base64"
	"encoding/binary"
	"unicode/utf16"
)

// wrapper is the whole command line script, a constant. The request (the user's script, parameters and
// settings) comes on standard input as one line of base64 JSON, so no value is ever part of a script text
// or a command line. The user's script runs in a runspace of its own, which keeps the wrapper's variables
// away from it, gives the output and every stream apart, and lets an exit in the script end only the script.
// The wrapper writes one line, <marker>:<envelope JSON>; the marker is random and the script never sees it.
const wrapper = `$mzB64 = [string]::Join('', @($input))
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false
$mzReq = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($mzB64.Trim())) | ConvertFrom-Json
function Write-MzEnvelope($value) {
  [Console]::Out.WriteLine($mzReq.marker + ':' + (ConvertTo-Json -InputObject $value -Depth 5 -Compress))
}
function ConvertTo-MzJson($value) {
  # Strings and values from the pipeline carry extra properties (such as PSPath) that would turn them into objects.
  if ($null -ne $value -and ($value.PSObject.BaseObject -is [string] -or $value.PSObject.BaseObject -is [ValueType])) { $value = $value.PSObject.BaseObject }
  $value
}
function ConvertTo-MzError($e) {
  [ordered]@{ message = [string]$e; errorId = [string]$e.FullyQualifiedErrorId; category = [string]$e.CategoryInfo; scriptStackTrace = [string]$e.ScriptStackTrace }
}
try {
  $mzDepth = [int]$mzReq.depth
  $mzParams = @{}
  if ($mzReq.parameters) { foreach ($p in $mzReq.parameters.PSObject.Properties) { $mzParams[$p.Name] = $p.Value } }
  if ($mzReq.sensitive) {
    foreach ($s in $mzReq.sensitive) {
      $sec = ConvertTo-SecureString -String ([string]$s.value) -AsPlainText -Force
      if ($s.credential) { $mzParams[$s.name] = New-Object System.Management.Automation.PSCredential ([string]$s.username, $sec) }
      else { $mzParams[$s.name] = $sec }
    }
  }
  $mz = [pscustomobject]@{
    Changed = $true; Failed = $false; Result = @{}; Diff = $null
    CheckMode = [bool]$mzReq.checkMode; DiffMode = [bool]$mzReq.diffMode
    Verbose = [bool]$mzReq.verbose; Debug = [bool]$mzReq.verbose; Tmpdir = [string]$mzReq.tmpdir
  }
  $rs = [RunspaceFactory]::CreateRunspace()
  $rs.Open()
  $rs.SessionStateProxy.SetVariable('mz', $mz)
  $rs.SessionStateProxy.SetVariable('ErrorActionPreference', [string]$mzReq.errorAction)
  $rs.SessionStateProxy.SetVariable('ProgressPreference', 'SilentlyContinue')
  if ($mz.Verbose) {
    $rs.SessionStateProxy.SetVariable('VerbosePreference', 'Continue')
    $rs.SessionStateProxy.SetVariable('DebugPreference', 'Continue')
  }
  if ($mz.CheckMode) { $rs.SessionStateProxy.SetVariable('WhatIfPreference', $true) }
  $ps = [PowerShell]::Create()
  $ps.Runspace = $rs
  [void]$ps.AddCommand('Set-Location').AddParameter('LiteralPath', [Environment]::CurrentDirectory)
  [void]$ps.Invoke()
  $ps.Commands.Clear()
  [void]$ps.AddScript([string]$mzReq.script).AddParameters($mzParams)
  $mzOut = @()
  $mzErrors = @()
  $mzFailed = $false
  try { $mzOut = @($ps.Invoke()) } catch {
    $mzFailed = $true
    # Invoke wraps the script's terminating error in a MethodInvocationException.
    $x = $_.Exception
    if ($x -is [System.Management.Automation.MethodInvocationException] -and $x.InnerException) { $x = $x.InnerException }
    if ($x.ErrorRecord) { $mzErrors += ConvertTo-MzError $x.ErrorRecord } else { $mzErrors += [ordered]@{ message = [string]$x.Message } }
  }
  $mzErrors = @($ps.Streams.Error | ForEach-Object { ConvertTo-MzError $_ }) + $mzErrors
  $mzEnv = [ordered]@{
    changed = [bool]$mz.Changed
    failed = ($mzFailed -or [bool]$mz.Failed)
    result = ConvertTo-Json -InputObject $mz.Result -Depth $mzDepth -Compress
    output = ConvertTo-Json -InputObject @($mzOut | ForEach-Object { ConvertTo-MzJson $_ }) -Depth $mzDepth -Compress
    error = @($mzErrors)
    warning = @($ps.Streams.Warning | ForEach-Object { [string]$_.Message })
    verbose = @($ps.Streams.Verbose | ForEach-Object { [string]$_.Message })
    debug = @($ps.Streams.Debug | ForEach-Object { [string]$_.Message })
    information = @($ps.Streams.Information | ForEach-Object { [string]$_.MessageData })
  }
  if ($mz.DiffMode -and $null -ne $mz.Diff) {
    foreach ($k in 'before', 'after') {
      $v = $mz.Diff.$k
      if ($null -eq $v) { $v = '' } elseif ($v -isnot [string]) { $v = ConvertTo-Json -InputObject $v -Depth $mzDepth }
      $mzEnv['diff' + $k] = [string]$v
    }
  }
  $ps.Dispose()
  $rs.Dispose()
  Write-MzEnvelope $mzEnv
} catch { Write-MzEnvelope ([ordered]@{ fatal = [string]$_.Exception.Message }) }`

// maxCommand keeps the encoded wrapper under the 32767 characters of a Windows command line.
const maxCommand = 30000

// encodeCommand writes script as -EncodedCommand takes it: base64 of UTF-16LE.
func encodeCommand(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	return base64.StdEncoding.EncodeToString(b)
}
