// SPDX-License-Identifier: Apache-2.0

package main

// The PowerShell scripts are constants; values reach them only as $params, through winps. They sit in a
// file every OS builds, so the tests can check that each cmdlet the plan names has a branch here.
const (
	// The zone is matched with -eq over the list, as -Name fails on a zone that does not exist.
	readScript = `$z = @(Get-DnsServerZone | Where-Object { $_.ZoneName -eq $params.name }) | Select-Object -First 1
if ($z) {
  $result = [pscustomobject]@{ name = [string]$z.ZoneName; type = [string]$z.ZoneType; dsIntegrated = [bool]$z.IsDsIntegrated
    replication = [string]$z.ReplicationScope; dynamicUpdate = [string]$z.DynamicUpdate
    masters = @($z.MasterServers | Where-Object { $_ } | ForEach-Object { [string]$_ }); forwarderTimeout = [int]$z.ForwarderTimeout
    reverse = [bool]$z.IsReverseLookupZone; autoCreated = [bool]$z.IsAutoCreated; zoneFile = [string]$z.ZoneFile
    partition = [string]$z.DirectoryPartitionName }
}`

	// applyScript runs one cmdlet, picked from this fixed list, with the arguments the task built.
	applyScript = `$a = @{}
foreach ($x in $params.args.psobject.Properties) { $a[$x.Name] = $x.Value }
# The cmdlets' output is dropped; a statement cannot be piped, so it is assigned.
$null = switch ($params.cmdlet) {
  'Add-DnsServerPrimaryZone' { Add-DnsServerPrimaryZone @a }
  'Add-DnsServerSecondaryZone' { Add-DnsServerSecondaryZone @a }
  'Add-DnsServerStubZone' { Add-DnsServerStubZone @a }
  'Add-DnsServerConditionalForwarderZone' { Add-DnsServerConditionalForwarderZone @a }
  'Set-DnsServerPrimaryZone' { Set-DnsServerPrimaryZone @a }
  'Set-DnsServerSecondaryZone' { Set-DnsServerSecondaryZone @a }
  'Set-DnsServerStubZone' { Set-DnsServerStubZone @a }
  'Set-DnsServerConditionalForwarderZone' { Set-DnsServerConditionalForwarderZone @a }
  'ConvertTo-DnsServerPrimaryZone' { ConvertTo-DnsServerPrimaryZone @a }
  'ConvertTo-DnsServerSecondaryZone' { ConvertTo-DnsServerSecondaryZone @a }
  'Remove-DnsServerZone' { Remove-DnsServerZone @a }
  default { throw "unknown change $($params.cmdlet)" }
}`
)
