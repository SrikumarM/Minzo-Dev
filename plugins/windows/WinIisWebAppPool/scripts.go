// SPDX-License-Identifier: Apache-2.0

package main

// The PowerShell scripts are constants; values reach them only as $params, through winps. They use
// IISAdministration's Get-IISServerManager: the pool is looked up by its exact name, never as a
// provider path, and each attribute is read and written through IIS's own schema, so its type
// (enum, flags, time span, number, bool) decides how the input text is converted and compared.
const helpers = `function ConvertTo-MzTyped($schema, [string]$text) {
  $inv = [Globalization.CultureInfo]::InvariantCulture
  switch ([string]$schema.Type) {
    'bool' { if ($text -eq 'true') { return $true }; if ($text -eq 'false') { return $false }; throw 'give true or false' }
    'enum' {
      foreach ($e in $schema.GetEnumValues()) { if ($e.Name -eq $text -or [string]$e.Value -eq $text) { return [int]$e.Value } }
      throw ('give one of ' + (@($schema.GetEnumValues() | ForEach-Object { $_.Name }) -join ', '))
    }
    'flags' {
      $v = 0
      foreach ($part in $text.Split(',')) {
        $t = $part.Trim()
        if (-not $t) { continue }
        $hit = @($schema.GetEnumValues() | Where-Object { $_.Name -eq $t -or [string]$_.Value -eq $t }) | Select-Object -First 1
        if (-not $hit) { throw ('give names from ' + (@($schema.GetEnumValues() | ForEach-Object { $_.Name }) -join ', ') + ', separated by commas') }
        $v = $v -bor [int]$hit.Value
      }
      return $v
    }
    'timeSpan' { return [TimeSpan]::Parse($text, $inv) }
    'uint' { return [uint32]::Parse($text, $inv) }
    'int' { return [int32]::Parse($text, $inv) }
    'int64' { return [int64]::Parse($text, $inv) }
    default { return $text }
  }
}
function ConvertFrom-MzTyped($schema, $value) {
  if ($null -eq $value) { return '' }
  switch ([string]$schema.Type) {
    'bool' { if ([bool]$value) { return 'true' }; return 'false' }
    'enum' { foreach ($e in $schema.GetEnumValues()) { if ([int64]$e.Value -eq [int64]$value) { return [string]$e.Name } }; return [string]$value }
    'flags' {
      $names = @()
      foreach ($e in $schema.GetEnumValues()) {
        $n = [int64]$e.Value
        if (($n -eq 0 -and [int64]$value -eq 0) -or ($n -ne 0 -and ([int64]$value -band $n) -eq $n)) { $names += [string]$e.Name }
      }
      return ($names -join ',')
    }
    'timeSpan' { return ([TimeSpan]$value).ToString('c') }
    default { return [string]$value }
  }
}
function Get-MzElement($el, [string]$key, [bool]$isList) {
  $parts = $key.Split('.')
  $n = $parts.Count - 1
  if ($isList) { $n = $parts.Count }
  for ($i = 0; $i -lt $n; $i++) { $el = $el.GetChildElement($parts[$i]) }
  $el
}
function Get-MzAttribute($el, [string]$key) {
  $att = (Get-MzElement $el $key $false).GetAttribute($key.Split('.')[-1])
  if ($null -eq $att) { throw 'IIS has no such setting' }
  $att
}
function Test-MzSecret([string]$key) { $key -like '*password' }
`

const (
	readScript = helpers + `$sm = Get-IISServerManager
$p = $sm.ApplicationPools[[string]$params.name]
$el = $p
if ($null -eq $p) { $el = $sm.ApplicationPoolDefaults }
$state = ''
if ($null -ne $p) { try { $state = [string]$p.State } catch { $state = 'Unknown' } }
$out = @()
foreach ($a in @($params.attrs)) {
  if ($null -eq $a) { continue }
  $key = [string]$a.key
  try {
    if ($a.isList) {
      $coll = (Get-MzElement $el $key $true).GetCollection()
      $vs = $coll.CreateElement().GetAttribute('value').Schema
      $cur = @(foreach ($x in $coll) { ConvertFrom-MzTyped $vs $x.GetAttributeValue('value') }) | Sort-Object
      $want = @(foreach ($v in @($a.list)) { if ($null -ne $v) { ConvertFrom-MzTyped $vs (ConvertTo-MzTyped $vs ([string]$v)) } }) | Sort-Object
      $out += [pscustomobject]@{ key = $key; current = (@($cur) -join ', '); equal = ((@($cur) -join "` + "`n" + `") -eq (@($want) -join "` + "`n" + `")) }
    } else {
      $att = Get-MzAttribute $el $key
      $want = ConvertTo-MzTyped $att.Schema ([string]$a.value)
      if (Test-MzSecret $key) {
        $out += [pscustomobject]@{ key = $key; current = ''; equal = ([string]$att.Value -ceq [string]$want) }
      } else {
        $cur = ConvertFrom-MzTyped $att.Schema $att.Value
        $out += [pscustomobject]@{ key = $key; current = $cur; equal = ($cur -eq (ConvertFrom-MzTyped $att.Schema $want)) }
      }
    }
  } catch { throw ('the input attributes, key ' + $key + ': ' + $_.Exception.Message) }
}
$result = [pscustomobject]@{ exists = ($null -ne $p); state = $state; attrs = $out }`

	// applyScript makes one change, picked from this fixed list, with the arguments the task built.
	applyScript = helpers + `function Set-MzAttrs($el, $attrs) {
  foreach ($a in @($attrs)) {
    if ($null -eq $a) { continue }
    $key = [string]$a.key
    try {
      if ($a.isList) {
        $coll = (Get-MzElement $el $key $true).GetCollection()
        $coll.Clear()
        foreach ($v in @($a.list)) {
          if ($null -eq $v) { continue }
          $x = $coll.CreateElement()
          $x.SetAttributeValue('value', (ConvertTo-MzTyped $x.GetAttribute('value').Schema ([string]$v)))
          $null = $coll.Add($x)
        }
      } else {
        $att = Get-MzAttribute $el $key
        $att.Value = ConvertTo-MzTyped $att.Schema ([string]$a.value)
      }
    } catch { throw ('the input attributes, key ' + $key + ': ' + $_.Exception.Message) }
  }
}
$sm = Get-IISServerManager
$a = $params.args
$name = [string]$a.name
$p = $sm.ApplicationPools[$name]
if ($null -eq $p -and $params.op -ne 'create' -and $params.op -ne 'remove') { throw ('the app pool ' + $name + ' does not exist') }
switch ([string]$params.op) {
  'create' {
    if ($null -ne $p) { throw ('the app pool ' + $name + ' exists already') }
    $p = $sm.ApplicationPools.Add($name)
    Set-MzAttrs $p $a.attrs
    $sm.CommitChanges()
  }
  'set' { Set-MzAttrs $p $a.attrs; $sm.CommitChanges() }
  'remove' { if ($null -ne $p) { $sm.ApplicationPools.Remove($p); $sm.CommitChanges() } }
  'start' { if ([string]$p.State -ne 'Started') { $null = $p.Start() } }
  'stop' { if ([string]$p.State -ne 'Stopped') { $null = $p.Stop() } }
  'recycle' { if ([string]$p.State -eq 'Started') { $null = $p.Recycle() } else { $null = $p.Start() } }
  default { throw ('unknown change ' + $params.op) }
}`
)
