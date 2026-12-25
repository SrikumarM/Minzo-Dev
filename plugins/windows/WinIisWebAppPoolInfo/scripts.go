// SPDX-License-Identifier: Apache-2.0

package main

// poolsScript lists the pools through IISAdministration's Get-IISServerManager, matching the name exactly.
// Each pool's attributes and child elements are written through IIS's schema: enums and flags by name,
// time spans as d.hh:mm:ss, collections as lists. Attributes named *password are left out, and environment variables give their names only.
const poolsScript = `function ConvertTo-MzValue($a) {
  $v = $a.Value
  if ($null -eq $v) { return $null }
  $s = $a.Schema
  switch ([string]$s.Type) {
    'enum' { foreach ($e in $s.GetEnumValues()) { if ([int64]$e.Value -eq [int64]$v) { return [string]$e.Name } }; return $v }
    'flags' {
      $names = @()
      foreach ($e in $s.GetEnumValues()) {
        $n = [int64]$e.Value
        if (($n -eq 0 -and [int64]$v -eq 0) -or ($n -ne 0 -and ([int64]$v -band $n) -eq $n)) { $names += [string]$e.Name }
      }
      return ($names -join ',')
    }
    'timeSpan' { return ([TimeSpan]$v).ToString('c') }
    'bool' { return [bool]$v }
    default { return $v }
  }
}
function ConvertTo-MzMap($el, [bool]$deep, [int]$depth) {
  $m = [ordered]@{}
  foreach ($a in $el.Attributes) {
    if (-not ([string]$a.Name -like '*password')) { $m[[string]$a.Name] = ConvertTo-MzValue $a }
  }
  if ($deep -and $depth -lt 5) {
    foreach ($c in $el.ChildElements) { $m[[string]$c.Schema.Name] = ConvertTo-MzNode $c ($depth + 1) }
  }
  $m
}
function ConvertTo-MzNode($c, [int]$depth) {
  if ($null -ne $c.Schema.CollectionSchema) { return ,@(foreach ($x in $c.GetCollection()) { ConvertTo-MzMap $x $true $depth }) }
  ConvertTo-MzMap $c $true $depth
}
$sm = Get-IISServerManager
$want = [string]$params.name
$list = @()
foreach ($p in @($sm.ApplicationPools | Sort-Object -Property Name)) {
  if ($want -and $p.Name -ne $want) { continue }
  $state = 'Unknown'
  try { $state = [string]$p.State } catch { }
  $m = [ordered]@{ name = [string]$p.Name; state = $state; attributes = (ConvertTo-MzMap $p $false 0) }
  foreach ($c in $p.ChildElements) {
    # environment variable values may hold connection strings or keys: names only
    if ([string]$c.Schema.Name -eq 'environmentVariables') { $m['environmentVariables'] = @(foreach ($x in $c.GetCollection()) { [string]$x.GetAttributeValue('name') }); continue }
    $m[[string]$c.Schema.Name] = ConvertTo-MzNode $c 1
  }
  $list += [pscustomobject]$m
}
$result = [pscustomobject]@{ pools = $list }`
