// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	iphlpapi     = windows.NewLazySystemDLL("iphlpapi.dll")
	getTCPTable  = iphlpapi.NewProc("GetTcpTable")
	getTCP6Table = iphlpapi.NewProc("GetTcp6Table")
)

// listConns reads the IPv4 and IPv6 connection tables; reading them needs no special rights.
func listConns(port int) ([]conn, error) {
	var out []conn
	for _, t := range []struct {
		proc *windows.LazyProc
		v6   bool
	}{{getTCPTable, false}, {getTCP6Table, true}} {
		buf, err := table(t.proc)
		if err != nil {
			return nil, err
		}
		conns, err := parseTable(buf, t.v6, port)
		if err != nil {
			return nil, err
		}
		out = append(out, conns...)
	}
	return out, nil
}

// table calls GetTcpTable or GetTcp6Table, growing the buffer while the table grows between calls.
func table(proc *windows.LazyProc) ([]byte, error) {
	size := uint32(4096)
	for range 8 {
		buf := make([]byte, size)
		rc, _, _ := proc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0)
		switch rc {
		case 0:
			return buf, nil
		case uintptr(windows.ERROR_INSUFFICIENT_BUFFER):
			size += 4096 // a few more rows, in case connections open meanwhile
			continue
		case uintptr(windows.ERROR_NO_DATA):
			return nil, nil
		}
		return nil, syscall.Errno(rc)
	}
	return nil, errors.New("the connection table kept growing")
}
