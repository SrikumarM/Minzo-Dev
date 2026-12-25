// SPDX-License-Identifier: Apache-2.0

package main

// recordScript reads the records of one zone through the DnsServer module. A zone that is not in the
// server's list gives zoneFound false, and a name with no records gives none (error 9714); other errors
// stop the task. data holds the record's own fields as the module names them, times as seconds.
const recordScript = `if (@(Get-DnsServerZone | Where-Object { $_.ZoneName -eq $params.zone }).Count -eq 0) {
  $result = @{ zoneFound = $false; records = @() }; return
}
$a = @{ ZoneName = $params.zone }
if ($params.name) { $a.Name = $params.name }
if ($params.type) { $a.RRType = $params.type }
if ($params.zoneScope) { $a.ZoneScope = $params.zoneScope }
$rr = @()
try { $rr = @(Get-DnsServerResourceRecord @a) } catch { if ([string]$_.FullyQualifiedErrorId -notlike 'WIN32 9714,*') { throw } }
$result = @{ zoneFound = $true; records = @($rr | ForEach-Object {
  $data = [ordered]@{}
  foreach ($p in $_.RecordData.CimInstanceProperties) {
    $v = $p.Value
    $data[$p.Name] = if ($null -eq $v) { $null }
      elseif ($v -is [timespan]) { [int64]$v.TotalSeconds }
      elseif ($v -is [bool] -or $v -is [byte] -or $v -is [uint16] -or $v -is [uint32] -or $v -is [int]) { $v }
      elseif ($v -is [array]) { @($v | ForEach-Object { [string]$_ }) }
      else { [string]$v }
  }
  [ordered]@{ name = [string]$_.HostName; type = [string]$_.RecordType; ttl = [int64]$_.TimeToLive.TotalSeconds
    timestamp = if ($_.Timestamp) { $_.Timestamp.ToString('o') } else { $null }; data = $data }
}) }`
