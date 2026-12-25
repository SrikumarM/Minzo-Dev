// SPDX-License-Identifier: Apache-2.0

package main

// The PowerShell scripts are constants; values reach them only as $params, through winps. They sit in a
// file every OS builds, so the tests can check them.
const (
	// prelude reads the records of the name and type, and writes each one's key the same way for every script.
	// The name is matched with -eq over the type's records, as -Name fails on a name with no records.
	prelude = `$scope = @{}
if ($params.scope) { $scope['ZoneScope'] = [string]$params.scope }
function Get-MzRecords {
  @(Get-DnsServerResourceRecord -ZoneName $params.zone -RRType $params.type @scope | Where-Object { $_.HostName -eq $params.name })
}
function Get-MzRecord($r) {
  $d = $r.RecordData
  $v = switch ($params.type) {
    'A' { $d.IPv4Address } 'AAAA' { $d.IPv6Address } 'CNAME' { $d.HostNameAlias } 'DHCID' { $d.DHCID }
    'MX' { $d.MailExchange } 'NS' { $d.NameServer } 'PTR' { $d.PtrDomainName } 'SRV' { $d.DomainName } 'TXT' { $d.DescriptiveText }
    default { throw "unknown record type $($params.type)" }
  }
  $v = [string]$v
  $pr = 0; $w = 0; $po = 0
  if ($params.type -eq 'MX') { $pr = [int]$d.Preference }
  if ($params.type -eq 'SRV') { $pr = [int]$d.Priority; $w = [int]$d.Weight; $po = [int]$d.Port }
  [pscustomobject]@{ key = "$v|$pr|$w|$po"; value = $v; priority = $pr; weight = $w; port = $po
    ttl = [int]$r.TimeToLive.TotalSeconds; aged = ($null -ne $r.Timestamp) }
}
$keys = @($params.keys)
`
	readScript = prelude + `$result = @(Get-MzRecords | ForEach-Object { Get-MzRecord $_ })`

	removeScript = prelude + `foreach ($r in Get-MzRecords) {
  if ($keys -contains (Get-MzRecord $r).key) { Remove-DnsServerResourceRecord -ZoneName $params.zone -InputObject $r -Force @scope }
}`

	ttlScript = prelude + `foreach ($r in Get-MzRecords) {
  if ($keys -contains (Get-MzRecord $r).key) {
    $n = $r.Clone()
    $n.TimeToLive = [TimeSpan]::FromSeconds([int]$params.ttl)
    Set-DnsServerResourceRecord -ZoneName $params.zone -OldInputObject $r -NewInputObject $n @scope
  }
}`

	addScript = prelude + `foreach ($v in @($params.add)) {
  $a = @{ ZoneName = $params.zone; Name = $params.name; TimeToLive = [TimeSpan]::FromSeconds([int]$params.ttl) } + $scope
  if ($params.aging) { $a['AgeRecord'] = $true }
  if ($params.anyCanUpdate) { $a['AllowUpdateAny'] = $true }
  switch ($params.type) {
    'A' { $a['A'] = $true; $a['IPv4Address'] = $v.value }
    'AAAA' { $a['AAAA'] = $true; $a['IPv6Address'] = $v.value }
    'CNAME' { $a['CName'] = $true; $a['HostNameAlias'] = $v.value }
    'DHCID' { $a['DhcId'] = $true; $a['DhcpIdentifier'] = $v.value }
    'MX' { $a['MX'] = $true; $a['MailExchange'] = $v.value; $a['Preference'] = [uint16]$v.priority }
    'NS' { $a['NS'] = $true; $a['NameServer'] = $v.value }
    'PTR' { $a['Ptr'] = $true; $a['PtrDomainName'] = $v.value }
    'SRV' { $a['Srv'] = $true; $a['DomainName'] = $v.value; $a['Priority'] = [uint16]$v.priority; $a['Weight'] = [uint16]$v.weight; $a['Port'] = [uint16]$v.port }
    'TXT' { $a['Txt'] = $true; $a['DescriptiveText'] = $v.value }
    default { throw "unknown record type $($params.type)" }
  }
  Add-DnsServerResourceRecord @a | Out-Null
}`
)
