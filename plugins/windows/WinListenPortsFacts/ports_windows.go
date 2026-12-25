// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"fmt"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	iphlpapi                = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = iphlpapi.NewProc("GetExtendedTcpTable")
	procGetExtendedUdpTable = iphlpapi.NewProc("GetExtendedUdpTable")
)

const (
	tcpTableOwnerPIDAll = 5 // TCP_TABLE_OWNER_PID_ALL: every state, so tcpFilter can pick
	udpTableOwnerPID    = 1 // UDP_TABLE_OWNER_PID
)

type winSystem struct{ names map[uint32]string }

func newWinSystem() *winSystem { return &winSystem{} }

// table calls GetExtendedTcpTable or GetExtendedUdpTable, growing the buffer while the table grows.
func table(proc *windows.LazyProc, family, class uint32) ([]byte, error) {
	size := uint32(16 << 10)
	for {
		buf := make([]byte, size)
		rc, _, _ := proc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(family), uintptr(class), 0)
		switch syscall.Errno(rc) {
		case 0:
			return buf, nil // the parsers read the entry count, not the size
		case windows.ERROR_INSUFFICIENT_BUFFER:
			size += 4 << 10 // room for rows added before the next call
		default:
			return nil, fmt.Errorf("%s: %w", proc.Name, syscall.Errno(rc))
		}
	}
}

func (w *winSystem) Conns() ([]conn, error) {
	var out []conn
	for _, t := range []struct {
		proc          *windows.LazyProc
		family, class uint32
		parse         func([]byte) ([]conn, error)
	}{
		{procGetExtendedTcpTable, windows.AF_INET, tcpTableOwnerPIDAll, parseTCP4},
		{procGetExtendedTcpTable, windows.AF_INET6, tcpTableOwnerPIDAll, parseTCP6},
		{procGetExtendedUdpTable, windows.AF_INET, udpTableOwnerPID, parseUDP4},
		{procGetExtendedUdpTable, windows.AF_INET6, udpTableOwnerPID, parseUDP6},
	} {
		b, err := table(t.proc, t.family, t.class)
		if err != nil {
			return nil, err
		}
		rows, err := t.parse(b)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}

// snapshot reads every process name once; a snapshot needs no rights over the processes.
func (w *winSystem) snapshot() {
	w.names = map[uint32]string{}
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		w.names[e.ProcessID] = windows.UTF16ToString(e.ExeFile[:])
	}
}

func (w *winSystem) Process(pid uint32) proc {
	if w.names == nil {
		w.snapshot()
	}
	p := proc{Name: w.names[pid]}
	if pid == 0 || pid == 4 {
		return p // System Idle Process and System cannot be opened
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return p
	}
	defer windows.CloseHandle(h)
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) == nil {
		p.Start = time.Unix(0, created.Nanoseconds())
	}
	var tok windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &tok) == nil {
		defer tok.Close()
		if tu, err := tok.GetTokenUser(); err == nil {
			if name, domain, _, err := tu.User.Sid.LookupAccount(""); err == nil {
				p.User = domain + `\` + name
			} else {
				p.User = tu.User.Sid.String()
			}
		}
	}
	return p
}

func (w *winSystem) Elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }
