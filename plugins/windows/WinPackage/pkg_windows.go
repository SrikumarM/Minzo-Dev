// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/winps"
)

var uninstallKeys = []string{
	`SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\`,
	`SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\`,
}

type winMachine struct{}

func open() machine { return winMachine{} }

// Find reads the Uninstall keys, the applied patches or the app packages; none needs administrator rights.
func (winMachine) Find(provider, id string) (*entry, error) {
	switch provider {
	case "msp":
		return findPatch(id)
	case "msix":
		var p struct{ Name, Version, FullName string }
		err := winps.Run(winps.Script{Module: "Appx", Code: `$p = Get-AppxPackage -Name $params.name | Select-Object -First 1
if ($p) { $result = @{ Name = [string]$p.Name; Version = [string]$p.Version; FullName = [string]$p.PackageFullName } }`},
			map[string]string{"name": id}, &p)
		if err != nil || p.FullName == "" {
			return nil, err
		}
		return &entry{Name: p.Name, Version: p.Version, FullName: p.FullName}, nil
	}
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

var procEnumPatches = windows.NewLazySystemDLL("msi.dll").NewProc("MsiEnumPatchesExW")

// findPatch lists the products a patch is applied to, machine-wide.
// shortcut: per-user installs of the patch are not seen; add the user contexts if a patch is installed per user.
func findPatch(code string) (*entry, error) {
	if err := procEnumPatches.Find(); err != nil {
		return nil, fmt.Errorf("Windows Installer (msi.dll) is not available: %w", err)
	}
	const machineContext, applied = 4, 1
	e := &entry{Name: code}
	for i := uintptr(0); ; i++ {
		var patch, product [39]uint16
		rc, _, _ := procEnumPatches.Call(0, 0, machineContext, applied, i,
			uintptr(unsafe.Pointer(&patch[0])), uintptr(unsafe.Pointer(&product[0])), 0, 0, 0)
		switch syscall.Errno(rc) {
		case 0:
			if strings.EqualFold(windows.UTF16ToString(patch[:]), code) {
				e.Products = append(e.Products, windows.UTF16ToString(product[:]))
			}
		case windows.ERROR_NO_MORE_ITEMS:
			if len(e.Products) == 0 {
				return nil, nil
			}
			return e, nil
		default:
			return nil, fmt.Errorf("list the applied patches: %w", syscall.Errno(rc))
		}
	}
}

// Appx adds or removes an app package for the agent's user.
func (winMachine) Appx(file, fullName string) error {
	s := winps.Script{Module: "Appx", Timeout: time.Hour, Code: `Add-AppxPackage -Path $params.file`}
	if fullName != "" {
		s.Code = `Remove-AppxPackage -Package $params.fullName`
	}
	return winps.Run(s, map[string]string{"file": file, "fullName": fullName}, nil)
}

// Service tells whether a service is installed. Opening it with no rights to spare is enough: access
// denied means it exists.
func (winMachine) Service(name string) (bool, error) {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false, fmt.Errorf("open the service manager: %w", err)
	}
	defer windows.CloseServiceHandle(m)
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return false, err
	}
	h, err := windows.OpenService(m, n, windows.SERVICE_QUERY_STATUS)
	switch {
	case err == nil:
		windows.CloseServiceHandle(h)
		return true, nil
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
		return false, nil
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return true, nil
	}
	return false, fmt.Errorf("open the service %s: %w", name, err)
}

// FileVersion reads the file version of the version resource, as a.b.c.d.
func (winMachine) FileVersion(file string) (string, error) {
	size, err := windows.GetFileVersionInfoSize(file, nil)
	if err != nil {
		return "", fmt.Errorf("the file %s has no version to compare with createsVersion: %w", file, err)
	}
	buf := make([]byte, size)
	if err := windows.GetFileVersionInfo(file, 0, size, unsafe.Pointer(&buf[0])); err != nil {
		return "", fmt.Errorf("read the version of %s: %w", file, err)
	}
	var info *windows.VS_FIXEDFILEINFO
	var n uint32
	if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\`, unsafe.Pointer(&info), &n); err != nil || n == 0 {
		return "", fmt.Errorf("the file %s has no version to compare with createsVersion (%v)", file, err)
	}
	return fmt.Sprintf("%d.%d.%d.%d", info.FileVersionMS>>16, info.FileVersionMS&0xffff, info.FileVersionLS>>16, info.FileVersionLS&0xffff), nil
}

func (winMachine) Ready() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("installing or removing a package needs an agent running as administrator")
	}
	return nil
}

func (winMachine) Exec(c command) (int, error) {
	exe, err := program(c.Line)
	if err != nil {
		return 0, err
	}
	var job windows.Handle
	before := uint32(0)
	if c.Wait {
		if job, err = ownJob(); err != nil {
			return 0, fmt.Errorf("waitForChildren: put the task in a job object: %w", err)
		}
		if before, err = active(job); err != nil {
			return 0, err
		}
	}
	cmd := exec.Command(exe)
	cmd.Dir = c.Dir
	// The command line goes to the program as written, so installer arguments keep their own quoting.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: c.Line}
	var out task.LineLog
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	out.Flush()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		return 0, fmt.Errorf("run %s: %w", exe, err)
	}
	if c.Wait {
		return code, waitJob(job, before)
	}
	return code, nil
}

var (
	jobOnce sync.Once
	jobH    windows.Handle
	jobErr  error
)

// ownJob puts the task's own process in a new job object, so every process an installer starts, and
// the ones those start, is in it from its first moment.
func ownJob() (windows.Handle, error) {
	jobOnce.Do(func() {
		if jobH, jobErr = windows.CreateJobObject(nil, nil); jobErr == nil {
			jobErr = windows.AssignProcessToJobObject(jobH, windows.CurrentProcess())
		}
	})
	return jobH, jobErr
}

// jobAccounting is JOBOBJECT_BASIC_ACCOUNTING_INFORMATION.
type jobAccounting struct {
	TotalUserTime, TotalKernelTime, ThisPeriodTotalUserTime, ThisPeriodTotalKernelTime int64
	TotalPageFaultCount, TotalProcesses, ActiveProcesses, TotalTerminatedProcesses     uint32
}

// active counts the running processes in the job.
func active(job windows.Handle) (uint32, error) {
	var info jobAccounting
	if err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil {
		return 0, fmt.Errorf("waitForChildren: read the job object: %w", err)
	}
	return info.ActiveProcesses, nil
}

// waitJob waits until the job holds no more processes than before the installer started.
func waitJob(job windows.Handle, before uint32) error {
	logged := false
	for {
		n, err := active(job)
		if err != nil || n <= before {
			return err
		}
		if !logged {
			task.Log("Waiting for %d process(es) the installer started", n-before)
			logged = true
		}
		time.Sleep(time.Second)
	}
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
