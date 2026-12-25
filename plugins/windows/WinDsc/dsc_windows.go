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

// script is a constant: the request reaches it only as the MZ_DSC_REQUEST environment variable, and every
// value goes into the property hashtable as data. Exit 3 means no Invoke-DscResource, 4 no such module.
const script = `$req = $env:MZ_DSC_REQUEST | ConvertFrom-Json
if ($req.method -ne 'Test' -and $req.method -ne 'Set') { throw 'the method must be Test or Set' }
if (-not (Get-Command -Name Invoke-DscResource -ErrorAction SilentlyContinue)) { exit 3 }
$mods = @(Get-Module -ListAvailable -Name $req.module | Where-Object { -not $req.moduleVersion -or $_.Version -eq [version]$req.moduleVersion })
if ($mods.Count -eq 0) { exit 4 }
$p = @{}
foreach ($x in @($req.properties)) {
  switch ($x.type) {
    'bool' { $p[$x.name] = [bool]$x.value }
    'int' {
      $n = [long]::Parse($x.value, [Globalization.CultureInfo]::InvariantCulture)
      if ($n -ge [int]::MinValue -and $n -le [int]::MaxValue) { $p[$x.name] = [int]$n } else { $p[$x.name] = $n }
    }
    'list' { $p[$x.name] = [string[]]@($x.value) }
    default { $p[$x.name] = [string]$x.value }
  }
}
$m = $req.module
if ($req.moduleVersion) { $m = @{ ModuleName = $req.module; ModuleVersion = $req.moduleVersion } }
$r = @(Invoke-DscResource -Name $req.resource -ModuleName $m -Method $req.method -Property $p -Verbose:$false) | Where-Object { $null -ne $_ } | Select-Object -Last 1
if ($null -eq $r) { throw 'Invoke-DscResource returned no result' }
ConvertTo-Json -Compress -InputObject @{ inDesiredState = [bool]$r.InDesiredState; rebootRequired = [bool]$r.RebootRequired }`

type winDsc struct{}

func open() dsc { return winDsc{} }

func (winDsc) Ready() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("applying a DSC resource needs an agent running as administrator")
	}
	return nil
}

func (winDsc) Invoke(req request) (result, error) {
	elevated := windows.GetCurrentProcessToken().IsElevated()
	b, err := encode(req)
	if err != nil {
		return result{}, err
	}
	out, code, msg := powershell(script, "MZ_DSC_REQUEST="+string(b))
	if code != 0 {
		err := explain(code, msg, req)
		if code == 1 && !elevated {
			err = fmt.Errorf("%w (Invoke-DscResource in Windows PowerShell 5.1 needs an agent running as administrator)", err)
		}
		return result{}, err
	}
	var res result
	if err := json.Unmarshal(out, &res); err != nil {
		return result{}, fmt.Errorf("read the result of Invoke-DscResource: %w", err)
	}
	return res, nil
}

// powershell runs script in Windows PowerShell 5.1 and returns its standard output, or its exit code and
// error line. -EncodedCommand keeps the script's quotes intact, and the try/catch turns a failure into
// one plain line on standard error.
func powershell(script string, env ...string) (out []byte, code int, msg string) {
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
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, exit.ExitCode(), strings.TrimSpace(stderr.String())
		}
		if errors.Is(err, exec.ErrNotFound) {
			return nil, -1, "Windows PowerShell (powershell.exe) is not on this agent's PATH"
		}
		return nil, -1, fmt.Sprintf("powershell.exe: %v", err)
	}
	return bytes.TrimPrefix(out, []byte("\xef\xbb\xbf")), 0, ""
}
