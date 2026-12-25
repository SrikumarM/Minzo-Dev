// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	kernel32                      = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalMemoryStatusEx      = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetLogicalProcessorInfoEx = kernel32.NewProc("GetLogicalProcessorInformationEx")
	procGetSystemFirmwareTable    = kernel32.NewProc("GetSystemFirmwareTable")
	procGetTickCount64            = kernel32.NewProc("GetTickCount64")
)

// memoryStatusEx is MEMORYSTATUSEX; Length must be set before the call.
type memoryStatusEx struct {
	Length, MemoryLoad                                 uint32
	TotalPhys, AvailPhys, TotalPageFile, AvailPageFile uint64
	TotalVirtual, AvailVirtual, AvailExtendedVirtual   uint64
}

var _ = [1]struct{}{}[unsafe.Sizeof(memoryStatusEx{})-64] // the C layout

type winHost struct{}

func computerName(kind uint32) (string, error) {
	n := uint32(256)
	for {
		buf := make([]uint16, n)
		err := windows.GetComputerNameEx(kind, &buf[0], &n)
		if err == nil {
			return windows.UTF16ToString(buf[:n]), nil
		}
		if !errors.Is(err, windows.ERROR_MORE_DATA) || int(n) <= len(buf) {
			return "", err
		}
	}
}

func (winHost) Names() (names, error) {
	var n names
	var err error
	if n.DNSHost, err = computerName(windows.ComputerNameDnsHostname); err != nil {
		return n, fmt.Errorf("the host name: %w", err)
	}
	n.DNSDomain, _ = computerName(windows.ComputerNameDnsDomain)
	n.FQDN, _ = computerName(windows.ComputerNameDnsFullyQualified)
	n.NetBIOS, _ = computerName(windows.ComputerNameNetBIOS)
	return n, nil
}

func (winHost) Version() osVersion {
	v := windows.RtlGetVersion()
	return osVersion{v.MajorVersion, v.MinorVersion, v.BuildNumber, v.ProductType}
}

func (winHost) Reg(path, name string) (string, bool) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return "", false
	}
	defer k.Close()
	if s, _, err := k.GetStringValue(name); err == nil {
		return s, true
	}
	if n, _, err := k.GetIntegerValue(name); err == nil {
		return strconv.FormatUint(n, 10), true
	}
	return "", false
}

func (winHost) Memory() (memory, error) {
	m := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if rc, _, err := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); rc == 0 {
		return memory{}, err
	}
	return memory{m.TotalPhys, m.AvailPhys, m.TotalPageFile, m.AvailPageFile}, nil
}

func (winHost) CPUs() ([]byte, error) {
	const relationAll = 0xFFFF
	var n uint32
	procGetLogicalProcessorInfoEx.Call(relationAll, 0, uintptr(unsafe.Pointer(&n)))
	for tries := 0; tries < 4 && n > 0; tries++ {
		buf := make([]byte, n)
		rc, _, err := procGetLogicalProcessorInfoEx.Call(relationAll, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
		if rc != 0 {
			return buf[:n], nil
		}
		if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
			return nil, err
		}
	}
	return nil, errors.New("GetLogicalProcessorInformationEx gave no data")
}

func (winHost) Firmware() ([]byte, error) {
	const rsmb = 0x52534D42 // 'RSMB'
	n, _, err := procGetSystemFirmwareTable.Call(rsmb, 0, 0, 0)
	if n == 0 {
		return nil, err
	}
	buf := make([]byte, n)
	if got, _, err := procGetSystemFirmwareTable.Call(rsmb, 0, uintptr(unsafe.Pointer(&buf[0])), n); got == 0 || got > n {
		return nil, fmt.Errorf("read the SMBIOS table: %v", err)
	}
	return buf, nil
}

func sockaddr(a windows.SocketAddress) (netip.Addr, bool) {
	ip, ok := netip.AddrFromSlice(a.IP())
	if !ok {
		return ip, false
	}
	return ip.Unmap(), true
}

func (winHost) Adapters() ([]adapter, error) {
	const flags = 0x80 | 0x2 | 0x4 // include gateways, skip anycast and multicast
	size := uint32(16 << 10)
	var buf []byte
	for tries := 0; ; tries++ {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			break
		}
		if !errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) || tries > 3 {
			return nil, fmt.Errorf("GetAdaptersAddresses: %w", err)
		}
	}
	var out []adapter
	for a := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); a != nil; a = a.Next {
		x := adapter{Name: windows.UTF16PtrToString(a.FriendlyName), Description: windows.UTF16PtrToString(a.Description),
			DNSSuffix: windows.UTF16PtrToString(a.DnsSuffix), Index: a.IfIndex, MTU: a.Mtu, IfType: a.IfType,
			Metric4: a.Ipv4Metric, Up: a.OperStatus == windows.IfOperStatusUp, DHCP: a.Flags&0x4 != 0}
		if a.PhysicalAddressLength > 0 {
			mac := make([]byte, 0, 3*a.PhysicalAddressLength)
			for i, c := range a.PhysicalAddress[:a.PhysicalAddressLength] {
				if i > 0 {
					mac = append(mac, ':')
				}
				mac = fmt.Appendf(mac, "%02X", c)
			}
			x.MAC = string(mac)
		}
		if a.Ipv6IfIndex != 0 && x.Index == 0 {
			x.Index = a.Ipv6IfIndex
		}
		for u := a.FirstUnicastAddress; u != nil; u = u.Next {
			if ip, ok := sockaddr(u.Address); ok {
				x.Addrs = append(x.Addrs, netip.PrefixFrom(ip.WithZone(""), int(u.OnLinkPrefixLength)))
			}
		}
		for g := a.FirstGatewayAddress; g != nil; g = g.Next {
			if ip, ok := sockaddr(g.Address); ok {
				x.Gateways = append(x.Gateways, ip)
			}
		}
		for d := a.FirstDnsServerAddress; d != nil; d = d.Next {
			if ip, ok := sockaddr(d.Address); ok {
				x.DNS = append(x.DNS, ip)
			}
		}
		out = append(out, x)
	}
	return out, nil
}

func (winHost) Uptime() time.Duration {
	ms, _, _ := procGetTickCount64.Call()
	return time.Duration(ms) * time.Millisecond
}

func (winHost) Now() time.Time { return time.Now() }

func (winHost) Environ() []string { return os.Environ() }

func (winHost) User() (userInfo, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return userInfo{}, err
	}
	info := userInfo{SID: u.User.Sid.String()}
	info.Name, info.Domain, _, _ = u.User.Sid.LookupAccount("")
	info.Dir, _ = os.UserHomeDir()
	return info, nil
}

func (winHost) Join() (joinInfo, error) {
	var name *uint16
	var status uint32
	if err := windows.NetGetJoinInformation(nil, &name, &status); err != nil {
		return joinInfo{}, fmt.Errorf("NetGetJoinInformation: %w", err)
	}
	defer windows.NetApiBufferFree((*byte)(unsafe.Pointer(name)))
	return joinInfo{windows.UTF16PtrToString(name), status}, nil
}
