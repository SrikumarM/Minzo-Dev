// SPDX-License-Identifier: Apache-2.0

//go:build windows

package executor

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// BashPath returns the bash the script tasks run and the bash capability reports: the bash.exe of
// Git for Windows, else the first bash.exe on PATH that is not the WSL launcher (R11, KTD12).
func BashPath() (string, error) {
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\GitForWindows`, registry.QUERY_VALUE); err == nil {
		dir, _, err := k.GetStringValue("InstallPath")
		k.Close()
		if p := filepath.Join(dir, "bin", "bash.exe"); err == nil && isFile(p) {
			return p, nil
		}
	}
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		if p := filepath.Join(pf, "Git", "bin", "bash.exe"); isFile(p) {
			return p, nil
		}
	}
	sys, _ := windows.GetSystemDirectory()
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		dir = filepath.Clean(dir)
		// System32\bash.exe and the WindowsApps alias start WSL, not a bash for Windows paths.
		if !filepath.IsAbs(dir) || strings.EqualFold(dir, filepath.Clean(sys)) ||
			strings.Contains(strings.ToLower(dir)+`\`, `\windowsapps\`) {
			continue
		}
		if p := filepath.Join(dir, "bash.exe"); isFile(p) {
			return p, nil
		}
	}
	return "", errors.New("bash was not found: install Git for Windows or put bash.exe on PATH")
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// setCmdLine makes cmd start with exactly line as its command line (KTD12).
func setCmdLine(cmd *exec.Cmd, line string) {
	cmd.SysProcAttr.CmdLine = line
}
