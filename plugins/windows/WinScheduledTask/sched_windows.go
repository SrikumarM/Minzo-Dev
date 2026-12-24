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

// The scripts are constants: user values reach them only as MZ_ST_* environment variables. They use the
// Task Scheduler COM objects, which take names exactly, where the ScheduledTasks cmdlets read [ ] as wildcards.
const (
	connect = "$s = New-Object -ComObject Schedule.Service\n$s.Connect()\n"
	missing = "[System.IO.FileNotFoundException], [System.IO.DirectoryNotFoundException]"

	// A missing task writes nothing. No return: that would end the script with the caught error's exit code.
	getScript = connect + `$t = $null
try { $t = $s.GetFolder($env:MZ_ST_FOLDER).GetTask($env:MZ_ST_NAME) } catch ` + missing + ` { }
if ($t) {
  $p = $t.Definition.Principal
  ConvertTo-Json -Compress -InputObject @{ Xml = $t.Xml; User = [string]$p.UserId; LogonType = [int]$p.LogonType; RunLevel = [int]$p.RunLevel }
}`

	saveScript = connect + `$c = $env:MZ_ST_CHANGE | ConvertFrom-Json
if ($env:MZ_ST_CREATE -eq '1') {
  $f = $s.GetFolder('\')
  foreach ($n in @($env:MZ_ST_FOLDER.Split('\') | Where-Object { $_ })) {
    try { $f = $f.GetFolder($n) } catch ` + missing + ` { $f = $f.CreateFolder($n) }
  }
  $d = $s.NewTask(0)
  # A task made here also runs on a laptop on battery.
  $d.Settings.DisallowStartIfOnBatteries = $false
  $d.Settings.StopIfGoingOnBatteries = $false
} else {
  $f = $s.GetFolder($env:MZ_ST_FOLDER)
  $d = $f.GetTask($env:MZ_ST_NAME).Definition
}
if ($c.Action) {
  $d.Actions.Clear()
  $a = $d.Actions.Create(0)
  $a.Path = $c.Action.Command
  $a.Arguments = $c.Action.Arguments
  $a.WorkingDirectory = $c.Action.WorkingDirectory
}
if ($c.Trigger) {
  $d.Triggers.Clear()
  $t = $d.Triggers.Create([int]$c.Trigger.Type)
  if ($c.Trigger.Start) { $t.StartBoundary = $c.Trigger.Start }
  if ($c.Trigger.Type -eq 2) { $t.DaysInterval = 1 }
  if ($c.Trigger.Type -eq 3) { $t.DaysOfWeek = [int]$c.Trigger.Days; $t.WeeksInterval = 1 }
}
if ($c.User) { $d.Principal.UserId = $c.User; $d.Principal.LogonType = [int]$c.LogonType }
if ($null -ne $c.RunLevel) { $d.Principal.RunLevel = [int]$c.RunLevel }
if ($null -ne $c.Enabled) { $d.Settings.Enabled = [bool]$c.Enabled }
if ($null -ne $c.Description) { $d.RegistrationInfo.Description = $c.Description }
$u = $null
if ($d.Principal.UserId) { $u = $d.Principal.UserId }
$pw = $null
if ($env:MZ_ST_PASSWORD) { $pw = $env:MZ_ST_PASSWORD }
$f.RegisterTaskDefinition($env:MZ_ST_NAME, $d, 6, $u, $pw, $d.Principal.LogonType) | Out-Null`

	removeScript = connect + `$s.GetFolder($env:MZ_ST_FOLDER).DeleteTask($env:MZ_ST_NAME, 0)`
)

type winScheduler struct{}

func open() scheduler { return winScheduler{} }

func (winScheduler) Get(folder, name string) (*current, error) {
	out, err := powershell(getScript, "MZ_ST_FOLDER="+folder, "MZ_ST_NAME="+name)
	if err != nil {
		return nil, fmt.Errorf("read the task %s: %w", name, err)
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	var c current
	if err := json.Unmarshal(out, &c); err != nil {
		return nil, fmt.Errorf("read the task %s: %w", name, err)
	}
	return &c, nil
}

func (winScheduler) Save(folder, name string, create bool, c change, password string) error {
	if err := admin(); err != nil {
		return err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	flag := "0"
	if create {
		flag = "1"
	}
	// The password goes in an environment variable, never on the command line.
	_, err = powershell(saveScript, "MZ_ST_FOLDER="+folder, "MZ_ST_NAME="+name, "MZ_ST_CREATE="+flag, "MZ_ST_CHANGE="+string(b), "MZ_ST_PASSWORD="+password)
	return err
}

func (winScheduler) Remove(folder, name string) error {
	if err := admin(); err != nil {
		return err
	}
	_, err := powershell(removeScript, "MZ_ST_FOLDER="+folder, "MZ_ST_NAME="+name)
	return err
}

func admin() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("changing scheduled tasks needs an agent running as administrator")
	}
	return nil
}

// powershell runs script and returns its standard output. -EncodedCommand keeps the script's quotes intact,
// and the try/catch turns a failure into one plain line on standard error.
func powershell(script string, env ...string) ([]byte, error) {
	full := "[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false\n$ErrorActionPreference = 'Stop'\n$ProgressPreference = 'SilentlyContinue'\n" +
		"$WarningPreference = 'SilentlyContinue'\n$InformationPreference = 'SilentlyContinue'\n" +
		"try {\n" + script + "\n} catch { [Console]::Error.WriteLine($_.Exception.Message); exit 1 }\nexit 0"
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
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("this task needs powershell.exe, which is not on the PATH")
	}
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, fmt.Errorf("powershell.exe: %w", err)
	}
	return bytes.TrimPrefix(out, []byte("\xef\xbb\xbf")), nil
}
