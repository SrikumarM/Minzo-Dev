// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/internal/task"
)

// The WinHTTP calls, which x/sys does not wrap. They keep the setting in the WinHttpSettings registry value
// in a binary form of their own, so the task never writes that value itself.
var (
	winhttpDLL   = windows.NewLazySystemDLL("winhttp.dll")
	getDefault   = winhttpDLL.NewProc("WinHttpGetDefaultProxyConfiguration")
	setDefault   = winhttpDLL.NewProc("WinHttpSetDefaultProxyConfiguration")
	getIEProxy   = winhttpDLL.NewProc("WinHttpGetIEProxyConfigForCurrentUser")
	globalFreeFn = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")
)

type winHTTP struct{}

func open() winhttp { return winHTTP{} }

// call runs a WinHTTP call that returns a BOOL.
func call(p *windows.LazyProc, what string, arg unsafe.Pointer) error {
	if err := p.Find(); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if ok, _, err := p.Call(uintptr(arg)); ok == 0 {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

// take copies a string WinHTTP gave and frees it, as the caller must.
func take(p *uint16) string {
	if p == nil {
		return ""
	}
	s := windows.UTF16PtrToString(p)
	globalFreeFn.Call(uintptr(unsafe.Pointer(p)))
	return s
}

func (winHTTP) Get() (setting, error) {
	var info proxyInfo
	if err := call(getDefault, "read the WinHTTP proxy", unsafe.Pointer(&info)); err != nil {
		return setting{}, err
	}
	s := setting{take(info.proxy), take(info.bypass)}
	if info.accessType != accessNamedProxy || s.proxy == "" {
		return setting{}, nil
	}
	return s, nil
}

func (winHTTP) IE() (setting, error) {
	var c ieConfig
	if err := call(getIEProxy, "read the Internet Options proxy", unsafe.Pointer(&c)); err != nil {
		return setting{}, err
	}
	if take(c.autoConfigURL) != "" || c.autoDetect != 0 {
		task.Log("The Internet Options also detect the proxy or use a setup script; WinHTTP keeps only a fixed proxy, so only that is copied")
	}
	s := setting{take(c.proxy), take(c.bypass)}
	if s.proxy == "" {
		s.bypass = ""
	}
	return s, nil
}

func (winHTTP) Set(s setting) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("this change needs an agent running as administrator")
	}
	info := proxyInfo{accessType: accessNoProxy}
	if s.proxy != "" {
		info.accessType = accessNamedProxy
		var err error
		if info.proxy, err = windows.UTF16PtrFromString(s.proxy); err != nil {
			return err
		}
		if s.bypass != "" {
			if info.bypass, err = windows.UTF16PtrFromString(s.bypass); err != nil {
				return err
			}
		}
	}
	return call(setDefault, "set the WinHTTP proxy", unsafe.Pointer(&info))
}
