// SPDX-License-Identifier: Apache-2.0

package main

// The PowerShell scripts are constants; values reach them only as $params, through winps. They sit in a
// file every OS builds, so the tests can check that each cmdlet the task names has a branch here.
const (
	// findScript lists the reservations and leases of every IPv4 scope whose address or client matches. The
	// scopes are walked, as Get-DhcpServerv4Lease -ClientId needs a scope and -IPAddress fails on an unknown one.
	findScript = `$found = @{}
foreach ($s in @(Get-DhcpServerv4Scope)) {
  $scope = [string]$s.ScopeId
  $leases = @{}
  foreach ($l in @(Get-DhcpServerv4Lease -ScopeId $s.ScopeId -AllLeases)) { $leases[[string]$l.IPAddress] = $l }
  foreach ($r in @(Get-DhcpServerv4Reservation -ScopeId $s.ScopeId)) {
    $ip = [string]$r.IPAddress
    if (($params.ip -and $ip -eq $params.ip) -or ($params.mac -and $r.ClientId -eq $params.mac)) {
      $state = 'InactiveReservation'; $hn = ''
      if ($leases.ContainsKey($ip)) { $state = [string]$leases[$ip].AddressState; $hn = [string]$leases[$ip].HostName }
      $found[$ip] = [pscustomobject]@{ ip = $ip; scopeId = $scope; clientId = [string]$r.ClientId; reserved = $true
        name = [string]$r.Name; description = [string]$r.Description; hostName = $hn; state = $state }
    }
  }
  foreach ($l in $leases.Values) {
    $ip = [string]$l.IPAddress
    if (-not $found.ContainsKey($ip) -and (($params.ip -and $ip -eq $params.ip) -or ($params.mac -and $l.ClientId -eq $params.mac))) {
      $found[$ip] = [pscustomobject]@{ ip = $ip; scopeId = $scope; clientId = [string]$l.ClientId; reserved = $false
        name = ''; description = [string]$l.Description; hostName = [string]$l.HostName; state = [string]$l.AddressState }
    }
  }
}
$result = @($found.Values)`

	// applyScript runs one cmdlet, picked from this fixed list, with the arguments the task built. A lease is
	// added only when the address has none and removed only when it has one, as a reservation's removal may
	// keep or drop its lease.
	applyScript = `$a = @{}
foreach ($x in $params.args.psobject.Properties) { $a[$x.Name] = $x.Value }
function Test-MzLease { @(Get-DhcpServerv4Lease -ScopeId $a['ScopeId'] -AllLeases | Where-Object { [string]$_.IPAddress -eq [string]$a['IPAddress'] }).Count -gt 0 }
# The cmdlets' output is dropped; a statement cannot be piped, so it is assigned.
$null = switch ($params.cmdlet) {
  'Add-DhcpServerv4Reservation' { Add-DhcpServerv4Reservation @a }
  'Set-DhcpServerv4Reservation' { Set-DhcpServerv4Reservation @a }
  'Remove-DhcpServerv4Reservation' { Remove-DhcpServerv4Reservation @a }
  'Add-DhcpServerv4Lease' { if (-not (Test-MzLease)) { Add-DhcpServerv4Lease @a } }
  'Remove-DhcpServerv4Lease' { if (Test-MzLease) { Remove-DhcpServerv4Lease -IPAddress $a['IPAddress'] } }
  default { throw "unknown change $($params.cmdlet)" }
}`
)
