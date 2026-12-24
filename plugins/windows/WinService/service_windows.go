// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

var stateNames = map[svc.State]string{svc.Stopped: "stopped", svc.StartPending: "starting", svc.StopPending: "stopping",
	svc.Running: "running", svc.ContinuePending: "continuing", svc.PausePending: "pausing", svc.Paused: "paused"}

var startNames = map[uint32]string{windows.SERVICE_BOOT_START: "boot", windows.SERVICE_SYSTEM_START: "system", mgr.StartAutomatic: "auto",
	mgr.StartManual: "manual", mgr.StartDisabled: "disabled"}

type winService struct {
	m       *mgr.Mgr
	s       *mgr.Service
	name    string
	timeout time.Duration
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
		access |= windows.SERVICE_START | windows.SERVICE_STOP | windows.SERVICE_PAUSE_CONTINUE | windows.SERVICE_CHANGE_CONFIG
	}
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		m.Disconnect()
		return nil, err
	}
	sh, err := windows.OpenService(h, p, access)
	if err != nil {
		m.Disconnect()
		switch {
		case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
			return nil, fmt.Errorf("the service %s does not exist on this machine", name)
		case errors.Is(err, windows.ERROR_ACCESS_DENIED):
			return nil, fmt.Errorf("open the service %s: %w (changing a service needs the agent to run with administrator rights)", name, err)
		}
		return nil, fmt.Errorf("open the service %s: %w", name, err)
	}
	return &winService{m: m, s: &mgr.Service{Name: name, Handle: sh}, name: name, timeout: timeout}, nil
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

// SetStartMode changes the start type only; UpdateConfig would also write back every other field it read.
func (w *winService) SetStartMode(mode string) error {
	start := map[string]uint32{"auto": mgr.StartAutomatic, "delayed": mgr.StartAutomatic, "manual": mgr.StartManual, "disabled": mgr.StartDisabled}[mode]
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

func (w *winService) Start() error {
	if err := w.s.Start(); err != nil {
		return err
	}
	return w.settle(svc.Running)
}

func (w *winService) Stop() error {
	if _, err := w.s.Control(svc.Stop); err != nil {
		return err
	}
	return w.settle(svc.Stopped)
}

func (w *winService) Continue() error {
	if _, err := w.s.Control(svc.Continue); err != nil {
		return err
	}
	return w.settle(svc.Running)
}

// settle waits until the service leaves its pending state, and fails unless it reached want.
func (w *winService) settle(want svc.State) error {
	st, err := w.wait(func(s svc.State) bool { return s == want || s == svc.Stopped || s == svc.Running || s == svc.Paused })
	if err == nil && st != want {
		err = fmt.Errorf("the service %s is %s, not %s", w.name, stateNames[st], stateNames[want])
	}
	return err
}
