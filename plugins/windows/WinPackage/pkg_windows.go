// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"minzo.dev/plugins/internal/task"
)

var uninstallKeys = []string{
	`SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\`,
	`SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\`,
}

type winMachine struct{}

func open() machine { return winMachine{} }

// Find reads the Uninstall keys only, which needs no administrator rights.
func (winMachine) Find(id string) (*entry, error) {
	for _, base := range uninstallKeys {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, base+id, registry.QUERY_VALUE|registry.WOW64_64KEY)
		if errors.Is(err, registry.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf(`read HKLM\%s%s: %w`, base, id, err)
		}
		e := &entry{}
		e.Name, _, _ = k.GetStringValue("DisplayName")
		e.Version, _, _ = k.GetStringValue("DisplayVersion")
		e.QuietUninstall, _, _ = k.GetStringValue("QuietUninstallString")
		msi, _, _ := k.GetIntegerValue("WindowsInstaller")
		e.MSI = msi == 1
		k.Close()
		return e, nil
	}
	return nil, nil
}

func (winMachine) Exec(cmdline string) (int, error) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return 0, errors.New("installing or removing a package needs an agent running as administrator")
	}
	exe, err := program(cmdline)
	if err != nil {
		return 0, err
	}
	cmd := exec.Command(exe)
	// The command line goes to the program as written, so installer arguments keep their own quoting.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: cmdline}
	var out task.LineLog
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	out.Flush()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	if err != nil {
		return 0, fmt.Errorf("run %s: %w", exe, err)
	}
	return 0, nil
}

// program finds the program a command line starts with. An unquoted path with spaces, common in
// QuietUninstallString values, is tried one word longer at a time, as Windows itself does.
func program(cmdline string) (string, error) {
	s := strings.TrimSpace(cmdline)
	if rest, ok := strings.CutPrefix(s, `"`); ok {
		if name, _, ok := strings.Cut(rest, `"`); ok {
			return exec.LookPath(name)
		}
	}
	words := strings.Fields(s)
	for i := 1; i <= len(words); i++ {
		if p, err := exec.LookPath(strings.Join(words[:i], " ")); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("cannot find the program that starts the command line %s", cmdline)
}
