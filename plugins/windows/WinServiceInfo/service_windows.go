// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// winSystem asks only for read rights, so the task works on an agent that is not an administrator.
type winSystem struct{}

func newSystem() system { return winSystem{} }

func connect() (windows.Handle, error) {
	h, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT|windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		return 0, fmt.Errorf("open the service manager: %w", err)
	}
	return h, nil
}

// List lists services and drivers, as mgr.ListServices does for services only.
func (winSystem) List() ([]entry, error) {
	h, err := connect()
	if err != nil {
		return nil, err
	}
	defer windows.CloseServiceHandle(h)
	var buf []byte
	var needed, count uint32
	for {
		var p *byte
		if len(buf) > 0 {
			p = &buf[0]
		}
		err = windows.EnumServicesStatusEx(h, windows.SC_ENUM_PROCESS_INFO, windows.SERVICE_WIN32|windows.SERVICE_DRIVER, windows.SERVICE_STATE_ALL,
			p, uint32(len(buf)), &needed, &count, nil, nil)
		if err == nil {
			break
		}
		if !errors.Is(err, windows.ERROR_MORE_DATA) || needed <= uint32(len(buf)) {
			return nil, fmt.Errorf("list the services: %w", err)
		}
		buf = make([]byte, needed)
	}
	if count == 0 {
		return nil, nil
	}
	var out []entry
	for _, s := range unsafe.Slice((*windows.ENUM_SERVICE_STATUS_PROCESS)(unsafe.Pointer(&buf[0])), count) {
		out = append(out, entry{windows.UTF16PtrToString(s.ServiceName), windows.UTF16PtrToString(s.DisplayName)})
	}
	return out, nil
}

func (winSystem) Read(name string) (raw, error) {
	h, err := connect()
	if err != nil {
		return raw{}, err
	}
	defer windows.CloseServiceHandle(h)
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return raw{}, err
	}
	sh, err := windows.OpenService(h, p, windows.SERVICE_QUERY_CONFIG|windows.SERVICE_QUERY_STATUS|windows.SERVICE_ENUMERATE_DEPENDENTS)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return raw{}, errNoService
	}
	if err != nil {
		return raw{}, fmt.Errorf("open it: %w", err)
	}
	defer windows.CloseServiceHandle(sh)
	r := raw{Name: name}

	// The main configuration, read as mgr.Service.Config does; that one also needs every QueryServiceConfig2
	// level to work, and some fail for drivers.
	n := uint32(1024)
	var c *windows.QUERY_SERVICE_CONFIG
	for {
		b := make([]byte, n)
		c = (*windows.QUERY_SERVICE_CONFIG)(unsafe.Pointer(&b[0]))
		err := windows.QueryServiceConfig(sh, c, n, &n)
		if err == nil {
			break
		}
		if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) || n <= uint32(len(b)) {
			return raw{}, fmt.Errorf("read its configuration: %w", err)
		}
	}
	r.ServiceType, r.StartType, r.ErrorControl = c.ServiceType, c.StartType, c.ErrorControl
	r.Path, r.LoadOrderGroup = windows.UTF16PtrToString(c.BinaryPathName), windows.UTF16PtrToString(c.LoadOrderGroup)
	r.Username, r.DisplayName = windows.UTF16PtrToString(c.ServiceStartName), windows.UTF16PtrToString(c.DisplayName)
	r.Dependencies = unblock(c.Dependencies)

	var st windows.SERVICE_STATUS_PROCESS
	if err := windows.QueryServiceStatusEx(sh, windows.SC_STATUS_PROCESS_INFO, (*byte)(unsafe.Pointer(&st)), uint32(unsafe.Sizeof(st)), &n); err != nil {
		return raw{}, fmt.Errorf("read its status: %w", err)
	}
	r.State, r.ControlsAccepted, r.Win32ExitCode, r.ServiceExitCode = st.CurrentState, st.ControlsAccepted, st.Win32ExitCode, st.ServiceSpecificExitCode
	r.CheckPoint, r.WaitHint, r.ProcessID, r.Flags = st.CheckPoint, st.WaitHint, st.ProcessId, st.ServiceFlags

	// The QueryServiceConfig2 levels: a level Windows does not give for this service stays empty.
	u32 := func(b []byte) uint32 { return *(*uint32)(unsafe.Pointer(&b[0])) }
	if b, err := query2(sh, windows.SERVICE_CONFIG_DESCRIPTION); err == nil {
		r.Description = windows.UTF16PtrToString((*windows.SERVICE_DESCRIPTION)(unsafe.Pointer(&b[0])).Description)
	}
	if b, err := query2(sh, windows.SERVICE_CONFIG_DELAYED_AUTO_START_INFO); err == nil {
		r.DelayedAutoStart = u32(b) != 0
	}
	if b, err := query2(sh, windows.SERVICE_CONFIG_SERVICE_SID_INFO); err == nil {
		r.SidType = u32(b)
	}
	if b, err := query2(sh, windows.SERVICE_CONFIG_LAUNCH_PROTECTED); err == nil {
		r.LaunchProtection = u32(b)
	}
	if b, err := query2(sh, windows.SERVICE_CONFIG_PRESHUTDOWN_INFO); err == nil {
		r.PreShutdownTimeoutMs = u32(b)
	}
	if b, err := query2(sh, windows.SERVICE_CONFIG_REQUIRED_PRIVILEGES_INFO); err == nil {
		r.RequiredPrivileges = unblock(*(**uint16)(unsafe.Pointer(&b[0])))
	}
	if b, err := query2(sh, windows.SERVICE_CONFIG_FAILURE_ACTIONS_FLAG); err == nil {
		r.FailureNonCrash = u32(b) != 0
	}
	if b, err := query2(sh, windows.SERVICE_CONFIG_FAILURE_ACTIONS); err == nil {
		fa := (*windows.SERVICE_FAILURE_ACTIONS)(unsafe.Pointer(&b[0]))
		r.FailureResetPeriodSec = fa.ResetPeriod
		r.FailureCommand, r.FailureRebootMsg = windows.UTF16PtrToString(fa.Command), windows.UTF16PtrToString(fa.RebootMsg)
		if fa.Actions != nil {
			for _, a := range unsafe.Slice(fa.Actions, fa.ActionsCount) {
				r.FailureActions = append(r.FailureActions, rawAction{a.Type, a.Delay})
			}
		}
	}
	if b, err := query2(sh, windows.SERVICE_CONFIG_TRIGGER_INFO); err == nil {
		ti := (*triggerInfo)(unsafe.Pointer(&b[0]))
		if ti.Triggers != nil {
			for _, t := range unsafe.Slice(ti.Triggers, ti.Count) {
				g := ""
				if t.SubType != nil {
					g = t.SubType.String()
				}
				r.Triggers = append(r.Triggers, rawTrigger{t.Type, t.Action, g})
			}
		}
	}
	// Services that depend on this one, directly or through another.
	r.DependencyOf, _ = (&mgr.Service{Name: name, Handle: sh}).ListDependentServices(svc.AnyActivity)
	return r, nil
}

// triggerInfo and serviceTrigger are SERVICE_TRIGGER_INFO and SERVICE_TRIGGER (winsvc.h), which x/sys lacks.
// shortcut: the trigger data items are left out; read them here if a pipeline needs a trigger's data.
type triggerInfo struct {
	Count    uint32
	Triggers *serviceTrigger
	Reserved *byte
}

type serviceTrigger struct {
	Type, Action uint32
	SubType      *windows.GUID
	DataCount    uint32
	Data         *byte
}

// query2 reads one QueryServiceConfig2 level (as WinService does).
func query2(h windows.Handle, level uint32) ([]byte, error) {
	n := uint32(1024)
	for {
		b := make([]byte, n)
		err := windows.QueryServiceConfig2(h, level, &b[0], n, &n)
		if err == nil {
			return b, nil
		}
		if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) || n <= uint32(len(b)) {
			return nil, err
		}
	}
}

// unblock reads a list of strings ending in two zero characters (as WinService does).
func unblock(p *uint16) []string {
	var out []string
	for p != nil && *p != 0 {
		s := windows.UTF16PtrToString(p)
		out = append(out, s)
		p = (*uint16)(unsafe.Add(unsafe.Pointer(p), 2*(len(utf16.Encode([]rune(s)))+1)))
	}
	return out
}
