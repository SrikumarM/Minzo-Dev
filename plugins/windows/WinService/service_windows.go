// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"minzo.dev/plugins/internal/task"
)

var stateNames = map[svc.State]string{svc.Stopped: "stopped", svc.StartPending: "starting", svc.StopPending: "stopping",
	svc.Running: "running", svc.ContinuePending: "continuing", svc.PausePending: "pausing", svc.Paused: "paused"}

var startNames = map[uint32]string{windows.SERVICE_BOOT_START: "boot", windows.SERVICE_SYSTEM_START: "system", mgr.StartAutomatic: "auto",
	mgr.StartManual: "manual", mgr.StartDisabled: "disabled"}

var startCodes = map[string]uint32{"auto": mgr.StartAutomatic, "delayed": mgr.StartAutomatic, "manual": mgr.StartManual, "disabled": mgr.StartDisabled}

// The user service types (0x50, 0x60) have no constant in x/sys.
var typeCodes = map[string]uint32{"win32_own_process": windows.SERVICE_WIN32_OWN_PROCESS, "win32_share_process": windows.SERVICE_WIN32_SHARE_PROCESS,
	"user_own_service": 0x50, "user_share_service": 0x60, "kernel_driver": windows.SERVICE_KERNEL_DRIVER, "file_system_driver": windows.SERVICE_FILE_SYSTEM_DRIVER}

var errorCodes = map[string]uint32{"ignore": windows.SERVICE_ERROR_IGNORE, "normal": windows.SERVICE_ERROR_NORMAL,
	"severe": windows.SERVICE_ERROR_SEVERE, "critical": windows.SERVICE_ERROR_CRITICAL}

var sidCodes = map[string]uint32{"none": windows.SERVICE_SID_TYPE_NONE, "unrestricted": windows.SERVICE_SID_TYPE_UNRESTRICTED,
	"restricted": windows.SERVICE_SID_TYPE_RESTRICTED}

var actionCodes = map[string]int{"none": mgr.NoAction, "restart": mgr.ServiceRestart, "reboot": mgr.ComputerReboot, "run_command": mgr.RunCommand}

// userInstance marks the copy of a user service started for one signed-in user.
const userInstance = 0x80

func lookup[K comparable, V comparable](m map[K]V, v V) (K, bool) {
	for k, x := range m {
		if x == v {
			return k, true
		}
	}
	var zero K
	return zero, false
}

type winService struct {
	m       *mgr.Mgr
	s       *mgr.Service
	name    string
	timeout time.Duration
}

func adminHint(what string, err error) error {
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return fmt.Errorf("%s: %w (changing a service needs the agent to run with administrator rights)", what, err)
	}
	return fmt.Errorf("%s: %w", what, err)
}

// open asks for the least rights the run needs, so a check-only run works without administrator rights.
func open(name string, timeout time.Duration, readOnly bool) (service, error) {
	h, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return nil, fmt.Errorf("open the service manager: %w", err)
	}
	m := &mgr.Mgr{Handle: h}
	access := uint32(windows.SERVICE_QUERY_STATUS | windows.SERVICE_QUERY_CONFIG)
	if !readOnly {
		access |= windows.SERVICE_START | windows.SERVICE_STOP | windows.SERVICE_PAUSE_CONTINUE | windows.SERVICE_CHANGE_CONFIG | windows.SERVICE_ENUMERATE_DEPENDENTS
	}
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		m.Disconnect()
		return nil, err
	}
	sh, err := windows.OpenService(h, p, access)
	if err != nil {
		m.Disconnect()
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil, errNoService
		}
		return nil, adminHint("open the service "+name, err)
	}
	return &winService{m: m, s: &mgr.Service{Name: name, Handle: sh}, name: name, timeout: timeout}, nil
}

// create calls CreateService itself: mgr.CreateService would quote the path, which may already hold quotes and arguments.
func create(name string, c config, startMode, password string) error {
	h, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT|windows.SC_MANAGER_CREATE_SERVICE)
	if err != nil {
		return adminHint("open the service manager", err)
	}
	defer windows.CloseServiceHandle(h)
	sh, err := windows.CreateService(h, windows.StringToUTF16Ptr(name), windows.StringToUTF16Ptr(c.DisplayName), windows.SERVICE_QUERY_STATUS,
		serviceType(c), startCodes[startMode], errorCodes[c.ErrorControl], windows.StringToUTF16Ptr(c.Path), ptr(c.LoadOrderGroup),
		nil, block(c.Dependencies), accountPtr(c.Username), passwordPtr(c.Username, password))
	if err != nil {
		return adminHint("create the service "+name, err)
	}
	return windows.CloseServiceHandle(sh)
}

// ptr is nil for "", which CreateService reads as none.
func ptr(s string) *uint16 {
	if s == "" {
		return nil
	}
	return windows.StringToUTF16Ptr(s)
}

// accountPtr is nil for LocalSystem, which CreateService reads as LocalSystem.
func accountPtr(u string) *uint16 {
	if u == "LocalSystem" {
		return nil
	}
	return windows.StringToUTF16Ptr(u)
}

// passwordPtr is "" for a built-in account and nil for a managed or virtual one, as Windows asks.
func passwordPtr(user, password string) *uint16 {
	if password == "" && user != "LocalSystem" && !strings.HasPrefix(user, `NT AUTHORITY\`) {
		return nil
	}
	return windows.StringToUTF16Ptr(password)
}

// block writes names as a list of strings ending in two zero characters; an empty list is the two zeros alone.
func block(names []string) *uint16 {
	return &utf16.Encode([]rune(strings.Join(names, "\x00") + "\x00\x00"))[0]
}

func unblock(p *uint16) []string {
	var out []string
	for p != nil && *p != 0 {
		s := windows.UTF16PtrToString(p)
		out = append(out, s)
		p = (*uint16)(unsafe.Add(unsafe.Pointer(p), 2*(len(utf16.Encode([]rune(s)))+1)))
	}
	return out
}

func serviceType(c config) uint32 {
	t := typeCodes[c.ServiceType]
	if c.DesktopInteract {
		t |= windows.SERVICE_INTERACTIVE_PROCESS
	}
	return t
}

func (w *winService) Close() {
	w.s.Close()
	w.m.Disconnect()
}

// wait polls the service until done accepts its state or the timeout passes.
func (w *winService) wait(done func(svc.State) bool) (svc.State, error) {
	deadline := time.Now().Add(w.timeout)
	for {
		q, err := w.s.Query()
		if err != nil {
			return 0, fmt.Errorf("query the service %s: %w", w.name, err)
		}
		if done(q.State) {
			return q.State, nil
		}
		if time.Now().After(deadline) {
			return q.State, fmt.Errorf("the service %s is still %s after %s", w.name, stateNames[q.State], w.timeout)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func (w *winService) Status() (string, string, error) {
	st, err := w.wait(func(s svc.State) bool { return s == svc.Running || s == svc.Stopped || s == svc.Paused })
	if err != nil {
		return "", "", err
	}
	cfg, err := w.s.Config()
	if err != nil {
		return "", "", fmt.Errorf("read the configuration of %s: %w", w.name, err)
	}
	mode := startNames[cfg.StartType]
	if mode == "auto" && cfg.DelayedAutoStart {
		mode = "delayed"
	}
	return stateNames[st], mode, nil
}

// query2 reads one QueryServiceConfig2 level.
func (w *winService) query2(level uint32) ([]byte, error) {
	n := uint32(1024)
	for {
		b := make([]byte, n)
		err := windows.QueryServiceConfig2(w.s.Handle, level, &b[0], n, &n)
		if err == nil {
			return b, nil
		}
		if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) || n <= uint32(len(b)) {
			return nil, err
		}
	}
}

func (w *winService) Config() (config, error) {
	fail := func(err error) (config, error) {
		return config{}, fmt.Errorf("read the configuration of %s: %w", w.name, err)
	}
	m, err := w.s.Config()
	if err != nil {
		return fail(err)
	}
	c := config{DisplayName: m.DisplayName, Description: m.Description, Path: m.BinaryPathName, Username: m.ServiceStartName,
		LoadOrderGroup: m.LoadOrderGroup, Dependencies: m.Dependencies, DesktopInteract: m.ServiceType&windows.SERVICE_INTERACTIVE_PROCESS != 0}
	var ok bool
	base := m.ServiceType &^ (windows.SERVICE_INTERACTIVE_PROCESS | userInstance)
	if c.ServiceType, ok = lookup(typeCodes, base); !ok {
		c.ServiceType = fmt.Sprintf("0x%x", base)
	}
	c.ErrorControl, _ = lookup(errorCodes, m.ErrorControl)
	c.SidInfo, _ = lookup(sidCodes, m.SidType)
	b, err := w.query2(windows.SERVICE_CONFIG_REQUIRED_PRIVILEGES_INFO)
	if err != nil {
		return fail(err)
	}
	c.RequiredPrivileges = unblock(*(**uint16)(unsafe.Pointer(&b[0])))
	if b, err = w.query2(windows.SERVICE_CONFIG_PRESHUTDOWN_INFO); err != nil {
		return fail(err)
	}
	c.PreShutdownTimeoutMs = *(*uint32)(unsafe.Pointer(&b[0]))
	if b, err = w.query2(windows.SERVICE_CONFIG_FAILURE_ACTIONS); err != nil {
		return fail(err)
	}
	fa := (*windows.SERVICE_FAILURE_ACTIONS)(unsafe.Pointer(&b[0]))
	c.FailureResetPeriodSec = fa.ResetPeriod
	c.FailureCommand, c.FailureRebootMsg = windows.UTF16PtrToString(fa.Command), windows.UTF16PtrToString(fa.RebootMsg)
	if fa.Actions != nil {
		for _, a := range unsafe.Slice(fa.Actions, fa.ActionsCount) {
			t, _ := lookup(actionCodes, int(a.Type))
			c.FailureActions = append(c.FailureActions, action{t, a.Delay})
		}
	}
	if c.FailureNonCrash, err = w.s.RecoveryActionsOnNonCrashFailures(); err != nil {
		return fail(err)
	}
	return c, nil
}

// SetStartMode changes the start type only; UpdateConfig would also write back every other field it read.
func (w *winService) SetStartMode(mode string) error {
	start := startCodes[mode]
	if err := windows.ChangeServiceConfig(w.s.Handle, windows.SERVICE_NO_CHANGE, start, windows.SERVICE_NO_CHANGE,
		nil, nil, nil, nil, nil, nil, nil); err != nil {
		return err
	}
	if start != mgr.StartAutomatic {
		return nil
	}
	var d windows.SERVICE_DELAYED_AUTO_START_INFO
	if mode == "delayed" {
		d.IsDelayedAutoStartUp = 1
	}
	return windows.ChangeServiceConfig2(w.s.Handle, windows.SERVICE_CONFIG_DELAYED_AUTO_START_INFO, (*byte)(unsafe.Pointer(&d)))
}

// Set writes one setting. ChangeServiceConfig leaves a field with SERVICE_NO_CHANGE or a nil pointer as it is,
// so each call names only its own field; a pointer to "" clears a text field.
func (w *winService) Set(setting string, c config, password string) error {
	no := uint32(windows.SERVICE_NO_CHANGE)
	change := func(typ, errCtl uint32, path, group, deps, user, pw, display *uint16) error {
		return windows.ChangeServiceConfig(w.s.Handle, typ, no, errCtl, path, group, nil, deps, user, pw, display)
	}
	str := windows.StringToUTF16Ptr
	config2 := func(level uint32, p unsafe.Pointer) error {
		return windows.ChangeServiceConfig2(w.s.Handle, level, (*byte)(p))
	}
	switch setting {
	case "displayName":
		return change(no, no, nil, nil, nil, nil, nil, str(c.DisplayName))
	case "path":
		return change(no, no, str(c.Path), nil, nil, nil, nil, nil)
	case "serviceType", "desktopInteract":
		return change(serviceType(c), no, nil, nil, nil, nil, nil, nil)
	case "errorControl":
		return change(no, errorCodes[c.ErrorControl], nil, nil, nil, nil, nil, nil)
	case "loadOrderGroup":
		return change(no, no, nil, str(c.LoadOrderGroup), nil, nil, nil, nil)
	case "dependencies":
		return change(no, no, nil, nil, block(c.Dependencies), nil, nil, nil)
	case "username":
		return change(no, no, nil, nil, nil, str(c.Username), passwordPtr(c.Username, password), nil)
	case "description":
		d := windows.SERVICE_DESCRIPTION{Description: str(c.Description)}
		return config2(windows.SERVICE_CONFIG_DESCRIPTION, unsafe.Pointer(&d))
	case "sidInfo":
		t := sidCodes[c.SidInfo]
		return config2(windows.SERVICE_CONFIG_SERVICE_SID_INFO, unsafe.Pointer(&t))
	case "requiredPrivileges":
		p := block(c.RequiredPrivileges)
		return config2(windows.SERVICE_CONFIG_REQUIRED_PRIVILEGES_INFO, unsafe.Pointer(&p))
	case "preShutdownTimeoutMs":
		t := c.PreShutdownTimeoutMs
		return config2(windows.SERVICE_CONFIG_PRESHUTDOWN_INFO, unsafe.Pointer(&t))
	case "failureActions":
		// Windows ignores the reset period without actions, so both are always written together.
		var as []mgr.RecoveryAction
		for _, a := range c.FailureActions {
			if a.Type == "reboot" {
				enableShutdown()
			}
			as = append(as, mgr.RecoveryAction{Type: actionCodes[a.Type], Delay: time.Duration(a.DelayMs) * time.Millisecond})
		}
		if len(as) == 0 {
			return w.s.ResetRecoveryActions()
		}
		return w.s.SetRecoveryActions(as, c.FailureResetPeriodSec)
	case "failureCommand":
		return w.s.SetRecoveryCommand(c.FailureCommand)
	case "failureRebootMsg":
		return w.s.SetRebootMessage(c.FailureRebootMsg)
	case "failureActionsOnNonCrashFailure":
		return w.s.SetRecoveryActionsOnNonCrashFailures(c.FailureNonCrash)
	}
	return fmt.Errorf("unknown setting %s", setting)
}

// enableShutdown turns on the shutdown privilege, which Windows asks for before it takes a reboot action;
// a token without it keeps it off and the write fails with a plain message.
func enableShutdown() {
	var token windows.Token
	if windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token) != nil {
		return
	}
	defer token.Close()
	p := windows.Tokenprivileges{PrivilegeCount: 1, Privileges: [1]windows.LUIDAndAttributes{{Attributes: windows.SE_PRIVILEGE_ENABLED}}}
	if windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr("SeShutdownPrivilege"), &p.Privileges[0].Luid) == nil {
		windows.AdjustTokenPrivileges(token, false, &p, 0, nil, nil)
	}
}

func (w *winService) Start() error {
	if err := w.s.Start(); err != nil {
		return err
	}
	return w.settle(svc.Running)
}

func (w *winService) Stop(dependents bool) error {
	if dependents {
		names, err := w.s.ListDependentServices(svc.Active)
		if err != nil {
			return fmt.Errorf("list the services that depend on %s: %w", w.name, err)
		}
		// Windows lists them in the reverse of their start order, so each stops before what it needs.
		for _, n := range names {
			h, err := windows.OpenService(w.m.Handle, windows.StringToUTF16Ptr(n), windows.SERVICE_STOP|windows.SERVICE_QUERY_STATUS)
			if err != nil {
				return adminHint("open the dependent service "+n, err)
			}
			d := &winService{m: w.m, s: &mgr.Service{Name: n, Handle: h}, name: n, timeout: w.timeout}
			task.Log("Stopping %s, which depends on %s; it is not started again", n, w.name)
			err = d.Stop(false)
			d.s.Close()
			if err != nil {
				return err
			}
		}
	}
	if _, err := w.s.Control(svc.Stop); err != nil {
		if errors.Is(err, windows.ERROR_DEPENDENT_SERVICES_RUNNING) {
			return fmt.Errorf("%w (set forceDependentServices to stop the services that depend on %s first)", err, w.name)
		}
		return err
	}
	return w.settle(svc.Stopped)
}

func (w *winService) Pause() error {
	if _, err := w.s.Control(svc.Pause); err != nil {
		return err
	}
	return w.settle(svc.Paused)
}

func (w *winService) Continue() error {
	if _, err := w.s.Control(svc.Continue); err != nil {
		return err
	}
	return w.settle(svc.Running)
}

// Delete opens the service again with the delete right, which only this change needs.
func (w *winService) Delete() error {
	h, err := windows.OpenService(w.m.Handle, windows.StringToUTF16Ptr(w.name), windows.DELETE)
	if err != nil {
		return adminHint("open the service "+w.name, err)
	}
	defer windows.CloseServiceHandle(h)
	return windows.DeleteService(h)
}

// settle waits until the service leaves its pending state, and fails unless it reached want.
func (w *winService) settle(want svc.State) error {
	st, err := w.wait(func(s svc.State) bool { return s == want || s == svc.Stopped || s == svc.Running || s == svc.Paused })
	if err == nil && st != want {
		err = fmt.Errorf("the service %s is %s, not %s", w.name, stateNames[st], stateNames[want])
	}
	return err
}
