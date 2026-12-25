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
	"strconv"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// The scripts are constants: values reach them only as MZ_PF_* environment variables. A setting is
// matched with -eq, as a WQL filter would need the backslash in its name escaped.
const (
	find = `$s = @(Get-CimInstance -ClassName Win32_PageFileSetting | Where-Object { $_.Name -eq $env:MZ_PF_NAME })
`
	one = find + `if ($s.Count -ne 1) { throw "found $($s.Count) page file settings named $($env:MZ_PF_NAME), not one" }
`
	sizes = `$s[0] | Set-CimInstance -Property @{ InitialSize = [uint32]$env:MZ_PF_INITIAL; MaximumSize = [uint32]$env:MZ_PF_MAXIMUM }`

	readScript = `$cs = Get-CimInstance -ClassName Win32_ComputerSystem
$f = @(Get-CimInstance -ClassName Win32_PageFileSetting | ForEach-Object {
  [pscustomobject]@{ Name = [string]$_.Name; InitialSize = [int64]$_.InitialSize; MaximumSize = [int64]$_.MaximumSize } })
ConvertTo-Json -InputObject ([pscustomobject]@{ Automatic = [bool]$cs.AutomaticManagedPagefile; Files = $f }) -Compress -Depth 3`
	automaticScript = `Get-CimInstance -ClassName Win32_ComputerSystem | Set-CimInstance -Property @{ AutomaticManagedPagefile = ($env:MZ_PF_AUTOMATIC -eq 'true') }`
	// The new setting gets its name first, then its sizes, as some Windows versions refuse sizes on create.
	createScript = `New-CimInstance -ClassName Win32_PageFileSetting -Property @{ Name = $env:MZ_PF_NAME } | Out-Null
` + one + sizes
	updateScript = one + sizes
	removeScript = one + `$s[0] | Remove-CimInstance`
)

type winPager struct{}

func open() pager { return winPager{} }

func (winPager) Read() (settings, error) {
	out, err := powershell(readScript)
	if err != nil {
		return settings{}, fmt.Errorf("read the page file settings: %w", err)
	}
	var s settings
	if err := json.Unmarshal(out, &s); err != nil {
		return settings{}, fmt.Errorf("read the page file settings: %w", err)
	}
	return s, nil
}

func (winPager) FixedDrive(drive string) (bool, error) {
	root, err := windows.UTF16PtrFromString(drive + `\`)
	if err != nil {
		return false, err
	}
	return windows.GetDriveType(root) == windows.DRIVE_FIXED, nil
}

func (winPager) SetAutomatic(on bool) error {
	return change(automaticScript, "MZ_PF_AUTOMATIC="+strconv.FormatBool(on))
}

func (winPager) Create(name string, initial, maximum int64) error {
	return change(createScript, "MZ_PF_NAME="+name, "MZ_PF_INITIAL="+strconv.FormatInt(initial, 10), "MZ_PF_MAXIMUM="+strconv.FormatInt(maximum, 10))
}

func (winPager) Update(name string, initial, maximum int64) error {
	return change(updateScript, "MZ_PF_NAME="+name, "MZ_PF_INITIAL="+strconv.FormatInt(initial, 10), "MZ_PF_MAXIMUM="+strconv.FormatInt(maximum, 10))
}

func (winPager) Remove(name string) error { return change(removeScript, "MZ_PF_NAME="+name) }

func (winPager) Ready() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("changing the page file settings needs an agent running as administrator")
	}
	return nil
}

func change(script string, env ...string) error {
	_, err := powershell(script, env...)
	return err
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
