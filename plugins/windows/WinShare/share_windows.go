// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// The scripts are constants: user values reach them only as MZ_SHARE_* environment variables. Shares are
// matched with -eq over the full list; account SIDs are turned into names here, as the cmdlets take names.
const (
	findScript = `$all = @(Get-SmbShare | Where-Object { $_.Name -eq $env:MZ_SHARE_NAME })
$r = @($all | ForEach-Object {
  $s = $_
  $acc = @($s | Get-SmbShareAccess | ForEach-Object {
    $e = $_
    $sid = [string]$e.AccountName
    try { $sid = (New-Object System.Security.Principal.NTAccount($e.AccountName)).Translate([System.Security.Principal.SecurityIdentifier]).Value } catch { }
    [pscustomobject]@{ SID = $sid; Name = [string]$e.AccountName; Type = [string]$e.AccessControlType; Right = [string]$e.AccessRight }
  })
  [pscustomobject]@{ Name = [string]$s.Name; Path = [string]$s.Path; Description = [string]$s.Description; CachingMode = [string]$s.CachingMode
    EncryptData = [bool]$s.EncryptData; Special = [bool]$s.Special; ScopeName = [string]$s.ScopeName
    FolderEnumerationMode = [string]$s.FolderEnumerationMode; Access = $acc }
})
ConvertTo-Json -InputObject $r -Compress -Depth 4`
	params = `$p = @{}
foreach ($x in ($env:MZ_SHARE_PARAMS | ConvertFrom-Json).psobject.Properties) { $p[$x.Name] = $x.Value }
`
	createScript = params + `foreach ($k in 'FullAccess', 'ChangeAccess', 'ReadAccess', 'NoAccess') {
  if ($p.ContainsKey($k)) { $p[$k] = [string[]]@($p[$k] | ForEach-Object { ([System.Security.Principal.SecurityIdentifier]$_).Translate([System.Security.Principal.NTAccount]).Value }) }
}
New-SmbShare @p | Out-Null`
	// scope names the share's scope to a cmdlet only when the input scopeName is given.
	scope = `$sc = @{}
if ($env:MZ_SHARE_SCOPE) { $sc['ScopeName'] = $env:MZ_SHARE_SCOPE }
`
	setScript = params + scope + `Set-SmbShare -Name $env:MZ_SHARE_NAME @sc @p -Force`
	// An account that no longer exists has no name; its SID is passed as written.
	account = scope + `$a = $env:MZ_SHARE_SID
try { $a = ([System.Security.Principal.SecurityIdentifier]$env:MZ_SHARE_SID).Translate([System.Security.Principal.NTAccount]).Value } catch { }
`
	removeScript = scope + `Remove-SmbShare -Name $env:MZ_SHARE_NAME @sc -Force`
)

var accessScripts = map[string]string{
	"grant":   account + `Grant-SmbShareAccess -Name $env:MZ_SHARE_NAME @sc -AccountName $a -AccessRight $env:MZ_SHARE_RIGHT -Force | Out-Null`,
	"revoke":  account + `Revoke-SmbShareAccess -Name $env:MZ_SHARE_NAME @sc -AccountName $a -Force | Out-Null`,
	"block":   account + `Block-SmbShareAccess -Name $env:MZ_SHARE_NAME @sc -AccountName $a -Force | Out-Null`,
	"unblock": account + `Unblock-SmbShareAccess -Name $env:MZ_SHARE_NAME @sc -AccountName $a -Force | Out-Null`,
}

type winShares struct{}

func open() shares { return winShares{} }

func (winShares) Find(name string) ([]share, error) {
	out, err := powershell(findScript, "MZ_SHARE_NAME="+name)
	if err != nil {
		return nil, fmt.Errorf("read the shares: %w", err)
	}
	var found []share
	if err := json.Unmarshal(out, &found); err != nil {
		return nil, fmt.Errorf("read the shares: %w", err)
	}
	return found, nil
}

// Resolve reads .\name as this machine's account, as the lookup does not know the dot.
func (winShares) Resolve(account string) (member, error) {
	if rest, ok := strings.CutPrefix(account, `.\`); ok {
		host, err := windows.ComputerName()
		if err != nil {
			return member{}, err
		}
		account = host + `\` + rest
	}
	sid, _, _, err := windows.LookupSID("", account)
	if errors.Is(err, windows.ERROR_NONE_MAPPED) {
		return member{}, fmt.Errorf("the account %s is not found", account)
	}
	if err != nil {
		return member{}, fmt.Errorf("look up the account %s: %w", account, err)
	}
	name, domain, _, err := sid.LookupAccount("")
	if err != nil {
		return member{sid.String(), account}, nil
	}
	if domain != "" {
		name = domain + `\` + name
	}
	return member{sid.String(), name}, nil
}

func (winShares) Create(p map[string]any) error { return change(createScript, p, "") }

func (winShares) Set(name, scope string, p map[string]any) error {
	return change(setScript, p, name, "MZ_SHARE_SCOPE="+scope)
}

func (winShares) Access(name, scope, op, sid, right string) error {
	script, ok := accessScripts[op]
	if !ok {
		return fmt.Errorf("unknown access change %s", op)
	}
	if err := admin(); err != nil {
		return err
	}
	_, err := powershell(script, "MZ_SHARE_NAME="+name, "MZ_SHARE_SCOPE="+scope, "MZ_SHARE_SID="+sid, "MZ_SHARE_RIGHT="+right)
	return err
}

func (winShares) Remove(name, scope string) error {
	if err := admin(); err != nil {
		return err
	}
	_, err := powershell(removeScript, "MZ_SHARE_NAME="+name, "MZ_SHARE_SCOPE="+scope)
	return err
}

func change(script string, p map[string]any, name string, env ...string) error {
	if err := admin(); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = powershell(script, append([]string{"MZ_SHARE_PARAMS=" + string(b), "MZ_SHARE_NAME=" + name}, env...)...)
	return err
}

func admin() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("changing shares needs an agent running as administrator")
	}
	return nil
}

// powershell runs script and returns its standard output. -EncodedCommand keeps the script's quotes intact,
// and the try/catch turns a failure into one plain line on standard error.
func powershell(script string, env ...string) ([]byte, error) {
	full := "[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false\n$ErrorActionPreference = 'Stop'\n$ProgressPreference = 'SilentlyContinue'\n" +
		// Warnings and information would otherwise reach standard output and spoil the JSON.
		"$WarningPreference = 'SilentlyContinue'\n$InformationPreference = 'SilentlyContinue'\n" +
		"try {\n" + script + "\n} catch { [Console]::Error.WriteLine($_.Exception.Message); exit 1 }"
	u := utf16.Encode([]rune(full))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, fmt.Errorf("powershell.exe: %w", err)
	}
	return bytes.TrimPrefix(out, []byte("\xef\xbb\xbf")), nil
}
