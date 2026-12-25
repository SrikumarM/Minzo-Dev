// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The WinINet and RAS calls, which x/sys does not wrap. InternetSetOption with the per-connection option
// list writes the account's Connections registry values in WinINet's own binary form and tells running
// programs, so the task never writes those values itself.
var (
	wininet      = windows.NewLazySystemDLL("wininet.dll")
	queryOption  = wininet.NewProc("InternetQueryOptionW")
	setOption    = wininet.NewProc("InternetSetOptionW")
	rasEnum      = windows.NewLazySystemDLL("rasapi32.dll").NewProc("RasEnumEntriesW")
	globalFreeFn = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")
)

const errorBufferTooSmall = 603 // a RAS error code

type winInet struct{}

func open() inet { return winInet{} }

func (winInet) Connections() ([]string, error) {
	if err := rasEnum.Find(); err != nil {
		return nil, fmt.Errorf("list the dial-up and VPN connections: %w", err)
	}
	buf := make([]rasEntryName, 1)
	for range 4 {
		one := uint32(unsafe.Sizeof(buf[0]))
		buf[0].size = one
		cb, n := one*uint32(len(buf)), uint32(0)
		rc, _, _ := rasEnum.Call(0, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&cb)), uintptr(unsafe.Pointer(&n)))
		switch rc {
		case 0:
			names := make([]string, 0, n)
			for _, e := range buf[:n] {
				names = append(names, windows.UTF16ToString(e.name[:]))
			}
			return names, nil
		case errorBufferTooSmall:
			buf = make([]rasEntryName, cb/one+1)
		default:
			return nil, fmt.Errorf("list the dial-up and VPN connections: %w", windows.Errno(rc))
		}
	}
	return nil, fmt.Errorf("list the dial-up and VPN connections: the list kept growing")
}

// str is the string in an option's value: written by the caller, or by WinINet on a query.
func str(o *perConnOption) **uint16 { return (**uint16)(unsafe.Pointer(&o.value)) }

// take copies a string WinINet gave and frees it, as the caller must.
func take(o *perConnOption) string {
	p := *str(o)
	if p == nil {
		return ""
	}
	s := windows.UTF16PtrToString(p)
	globalFreeFn.Call(uintptr(unsafe.Pointer(p)))
	return s
}

// list builds the option list for conn; "" means the LAN settings.
func list(conn string, opts []perConnOption) (*perConnList, error) {
	l := &perConnList{count: uint32(len(opts)), options: &opts[0]}
	l.size = uint32(unsafe.Sizeof(*l))
	if conn != "" {
		var err error
		if l.connection, err = windows.UTF16PtrFromString(conn); err != nil {
			return nil, err
		}
	}
	return l, nil
}

func query(conn string, opts []perConnOption) error {
	if err := queryOption.Find(); err != nil {
		return err
	}
	l, err := list(conn, opts)
	if err != nil {
		return err
	}
	size := l.size
	if ok, _, err := queryOption.Call(0, optPerConnection, uintptr(unsafe.Pointer(l)), uintptr(unsafe.Pointer(&size))); ok == 0 {
		return err
	}
	return nil
}

func (winInet) Get(conn string) (setting, error) {
	opts := []perConnOption{{option: perConnFlagsUI}, {option: perConnProxyServer}, {option: perConnProxyBypass}, {option: perConnAutoConfigURL}}
	err := query(conn, opts)
	if err != nil {
		// Only Windows 7 and later know the flags as Internet Options shows them; older ones keep one set.
		opts[0] = perConnOption{option: perConnFlags}
		for i := 1; i < len(opts); i++ {
			opts[i].value = 0
		}
		err = query(conn, opts)
	}
	if err != nil {
		return setting{}, fmt.Errorf("read the Internet Options proxy: %w", err)
	}
	flags := uint32(opts[0].value)
	proxy, bypass, script := take(&opts[1]), take(&opts[2]), take(&opts[3])
	s := setting{autoDetect: flags&proxyTypeAutoDetect != 0}
	if flags&proxyTypeProxy != 0 {
		s.proxy, s.bypass = proxy, bypass
	}
	if flags&proxyTypeAutoProxyURL != 0 {
		s.autoConfigURL = script
	}
	return s, nil
}

func (winInet) Set(conn string, s setting) error {
	if err := setOption.Find(); err != nil {
		return err
	}
	flags := uintptr(proxyTypeDirect)
	if s.proxy != "" {
		flags |= proxyTypeProxy
	}
	if s.autoConfigURL != "" {
		flags |= proxyTypeAutoProxyURL
	}
	if s.autoDetect {
		flags |= proxyTypeAutoDetect
	}
	opts := []perConnOption{{perConnFlags, flags}, {option: perConnProxyServer}, {option: perConnProxyBypass}, {option: perConnAutoConfigURL}}
	// The strings are written even when turned off, so no stale proxy or script stays behind the unticked box.
	texts := []string{s.proxy, s.bypass, s.autoConfigURL}
	keep := make([]*uint16, len(texts)) // the option values hide these pointers from the collector
	for i, t := range texts {
		p, err := windows.UTF16PtrFromString(t)
		if err != nil {
			return err
		}
		keep[i], *str(&opts[i+1]) = p, p
	}
	l, err := list(conn, opts)
	if err != nil {
		return err
	}
	ok, _, err := setOption.Call(0, optPerConnection, uintptr(unsafe.Pointer(l)), uintptr(l.size))
	runtime.KeepAlive(keep)
	runtime.KeepAlive(opts)
	if ok == 0 {
		return fmt.Errorf("set the Internet Options proxy: %w", err)
	}
	// Tell running programs, as Internet Options does when OK is pressed.
	setOption.Call(0, optSettingsChanged, 0, 0)
	setOption.Call(0, optRefresh, 0, 0)
	return nil
}
