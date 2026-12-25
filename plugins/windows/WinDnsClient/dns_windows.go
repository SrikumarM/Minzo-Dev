// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Flags of IP_ADAPTER_ADDRESSES that x/sys does not name.
const (
	adapterIPv4Enabled = 0x80
	adapterIPv6Enabled = 0x100
)

// setScript is a constant: values reach it only as MZ_DNS_* environment variables, already checked.
// It changes the settings of one family by piping that family's instance, as -InterfaceAlias reads *
// and [ as wildcards and a call by interface alone would change both families.
const setScript = `$x = @(Get-DnsClientServerAddress -InterfaceIndex ([uint32]$env:MZ_DNS_INDEX) -AddressFamily $env:MZ_DNS_FAMILY)
if ($x.Count -ne 1) { throw "the interface $($env:MZ_DNS_INDEX) has no $($env:MZ_DNS_FAMILY) DNS settings" }
if ($env:MZ_DNS_SERVERS) { $x | Set-DnsClientServerAddress -ServerAddresses ($env:MZ_DNS_SERVERS -split ',') }
else { $x | Set-DnsClientServerAddress -ResetServerAddresses }`

type winDNS struct{}

func open() dnsClient { return winDNS{} }

// Adapters lists the adapters with GetAdaptersAddresses, and reads the servers set by hand from the
// NameServer value Windows keeps per interface, as the list in use mixes in DHCP and fallback servers.
func (winDNS) Adapters() ([]adapter, error) {
	size := uint32(16 << 10)
	var buf []byte
	for range 4 {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_SKIP_ANYCAST|windows.GAA_FLAG_SKIP_MULTICAST, 0,
			(*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			break
		}
		if err == windows.ERROR_NO_DATA {
			return nil, nil
		}
		if err != windows.ERROR_BUFFER_OVERFLOW {
			return nil, fmt.Errorf("list the network adapters: %w", err)
		}
		buf = nil
	}
	if buf == nil {
		return nil, errors.New("list the network adapters: the list kept growing")
	}
	var out []adapter
	for aa := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); aa != nil; aa = aa.Next {
		a := adapter{
			Alias:    windows.UTF16PtrToString(aa.FriendlyName),
			Index:    aa.IfIndex,
			Up:       aa.OperStatus == windows.IfOperStatusUp,
			Loopback: aa.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK,
			Enabled:  [2]bool{aa.Flags&adapterIPv4Enabled != 0, aa.Flags&adapterIPv6Enabled != 0},
		}
		if a.Index == 0 {
			a.Index = aa.Ipv6IfIndex
		}
		guid := windows.BytePtrToString(aa.AdapterName)
		for f, svc := range [2]string{"Tcpip", "Tcpip6"} {
			s, err := nameServers(svc, guid)
			if err != nil {
				return nil, fmt.Errorf("read the DNS servers of %s: %w", a.Alias, err)
			}
			a.Static[f] = s
		}
		for d := aa.FirstDnsServerAddress; d != nil; d = d.Next {
			if ip, ok := netip.AddrFromSlice(d.Address.IP()); ok {
				a.Active = append(a.Active, ip.Unmap().String())
			}
		}
		out = append(out, a)
	}
	return out, nil
}

// nameServers reads the servers set by hand for one interface, canonical where they parse.
func nameServers(svc, guid string) ([]string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\`+svc+`\Parameters\Interfaces\`+guid, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer k.Close()
	v, _, err := k.GetStringValue("NameServer")
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		if a, err := netip.ParseAddr(s); err == nil {
			s = a.String()
		}
		out = append(out, s)
	}
	return out, nil
}

var errNoPowerShell = errors.New("powershell.exe is not on this machine; the task needs Windows PowerShell with the DnsClient module")

func (winDNS) Ready() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("changing DNS servers needs an agent running as administrator")
	}
	if _, err := exec.LookPath("powershell.exe"); err != nil {
		return errNoPowerShell
	}
	return nil
}

func (winDNS) Set(a adapter, f family, servers []string) error {
	_, err := powershell(setScript, "MZ_DNS_INDEX="+strconv.FormatUint(uint64(a.Index), 10), "MZ_DNS_FAMILY="+f.String(),
		"MZ_DNS_SERVERS="+strings.Join(servers, ","))
	return err
}

// powershell runs script and returns its standard output. -EncodedCommand keeps the script's quotes intact,
// and the try/catch turns a failure into one plain line on standard error.
func powershell(script string, env ...string) ([]byte, error) {
	exe, err := exec.LookPath("powershell.exe")
	if err != nil {
		return nil, errNoPowerShell
	}
	full := "[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false\n$ErrorActionPreference = 'Stop'\n$ProgressPreference = 'SilentlyContinue'\n" +
		"$WarningPreference = 'SilentlyContinue'\n$InformationPreference = 'SilentlyContinue'\n" +
		"try {\n" + script + "\n} catch { [Console]::Error.WriteLine($_.Exception.Message); exit 1 }"
	u := utf16.Encode([]rune(full))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	cmd := exec.Command(exe, "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, fmt.Errorf("powershell.exe: %w", err)
	}
	return out, nil
}
