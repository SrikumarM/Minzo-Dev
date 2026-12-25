// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/smbios"
)

const (
	currentVersion = `SOFTWARE\Microsoft\Windows NT\CurrentVersion`
	sessionEnv     = `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`
)

// regs reads several values of one key into facts, leaving out the missing ones.
func regs(h host, key string, f map[string]any, pairs ...string) {
	for i := 0; i+1 < len(pairs); i += 2 {
		if v, ok := h.Reg(key, pairs[i]); ok {
			f[pairs[i+1]] = v
		}
	}
}

var archNames = map[string]string{"AMD64": "x86_64", "ARM64": "arm64", "x86": "i386", "IA64": "ia64"}

func platform(h host, _ inputs) (map[string]any, error) {
	n, err := h.Names()
	if err != nil {
		return nil, err
	}
	v := h.Version()
	f := map[string]any{"hostname": n.DNSHost, "fqdn": n.FQDN, "domain": n.DNSDomain, "nodename": n.NetBIOS,
		"netbios_name": n.NetBIOS, "system": "Win32NT", "os_family": "Windows"}
	if f["fqdn"] == "" {
		f["fqdn"] = n.DNSHost
	}
	build := strconv.FormatUint(uint64(v.Build), 10)
	ubr, _ := h.Reg(currentVersion, "UBR")
	if ubr == "" {
		ubr = "0"
	}
	f["kernel"] = fmt.Sprintf("%d.%d.%s.%s", v.Major, v.Minor, build, ubr)
	// The machine's own architecture: this task is a 64-bit x86 program, which also runs emulated on ARM64.
	if a, ok := h.Reg(sessionEnv, "PROCESSOR_ARCHITECTURE"); ok {
		f["architecture"], f["architecture2"] = archNames[a], a
		if f["architecture"] == "" {
			f["architecture"] = strings.ToLower(a)
		}
		f["userspace_bits"] = map[bool]string{true: "32", false: "64"}[a == "x86"]
	}
	up := h.Uptime()
	f["uptime_seconds"] = int64(up / time.Second)
	f["lastboot"] = h.Now().Add(-up).UTC().Format(time.RFC3339)
	regs(h, `SOFTWARE\Microsoft\Cryptography`, f, "MachineGuid", "machine_id")
	regs(h, currentVersion, f, "RegisteredOwner", "owner_name", "RegisteredOrganization", "owner_organization")
	return f, nil
}

var productTypes = map[byte]string{1: "workstation", 2: "domain_controller", 3: "server"}

func distribution(h host, _ inputs) (map[string]any, error) {
	v := h.Version()
	f := map[string]any{"os_product_type": productTypes[v.ProductType], "distribution_major_version": strconv.FormatUint(uint64(v.Major), 10)}
	ubr, _ := h.Reg(currentVersion, "UBR")
	if ubr == "" {
		ubr = "0"
	}
	f["distribution_version"] = fmt.Sprintf("%d.%d.%d.%s", v.Major, v.Minor, v.Build, ubr)
	name, _ := h.Reg(currentVersion, "ProductName")
	// Windows 11 keeps "Windows 10" in ProductName; its builds start at 22000.
	if v.Build >= 22000 && strings.HasPrefix(name, "Windows 10") {
		name = "Windows 11" + strings.TrimPrefix(name, "Windows 10")
	}
	if name == "" {
		name = "Windows"
	}
	f["os_name"], f["distribution"] = name, name
	regs(h, currentVersion, f, "EditionID", "os_edition_id", "DisplayVersion", "os_display_version",
		"InstallationType", "os_installation_type", "ProductId", "os_product_id")
	if s, ok := h.Reg(currentVersion, "InstallDate"); ok {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
			f["os_install_date"] = time.Unix(n, 0).UTC().Format(time.RFC3339)
		}
	}
	return f, nil
}

func user(h host, _ inputs) (map[string]any, error) {
	u, err := h.User()
	if err != nil {
		return nil, err
	}
	return map[string]any{"user_id": u.Name, "user_domain": u.Domain, "user_sid": u.SID, "user_dir": u.Dir}, nil
}

func powershell(h host, _ inputs) (map[string]any, error) {
	for _, k := range []string{`SOFTWARE\Microsoft\PowerShell\3\PowerShellEngine`, `SOFTWARE\Microsoft\PowerShell\1\PowerShellEngine`} {
		if v, ok := h.Reg(k, "PowerShellVersion"); ok {
			return map[string]any{"powershell_version": v}, nil
		}
	}
	return map[string]any{"powershell_version": ""}, nil
}

func bios(h host, _ inputs) (map[string]any, error) {
	raw, err := h.Firmware()
	if err != nil {
		return nil, err
	}
	s := smbios.Parse(raw)
	return map[string]any{"bios_date": s["biosDate"], "bios_version": s["biosVersion"], "bios_vendor": s["biosVendor"],
		"system_vendor": s["systemManufacturer"], "product_name": s["systemProduct"], "product_version": s["systemVersion"],
		"product_serial": s["systemSerial"], "product_uuid": s["systemUuid"]}, nil
}

func mem(h host, _ inputs) (map[string]any, error) {
	m, err := h.Memory()
	if err != nil {
		return nil, err
	}
	mb := func(b uint64) uint64 { return b >> 20 }
	swap := uint64(0)
	if m.TotalPageFile > m.TotalPhys {
		swap = m.TotalPageFile - m.TotalPhys // the commit limit counts the memory as well as the page files
	}
	return map[string]any{"memtotal_mb": mb(m.TotalPhys), "memfree_mb": mb(m.AvailPhys), "swaptotal_mb": mb(swap)}, nil
}

// cpuCounts reads GetLogicalProcessorInformationEx records: a relationship, the record size, then for a
// core (0) its flags, efficiency class, 20 reserved bytes, a group count and the group masks at offset 32.
// Packages (3) are sockets; the bits of a core's masks are its logical processors.
func cpuCounts(b []byte) (sockets, cores, threads int) {
	for len(b) >= 8 {
		rel, size := binary.LittleEndian.Uint32(b), int(binary.LittleEndian.Uint32(b[4:]))
		if size < 8 || size > len(b) {
			break
		}
		r := b[:size]
		switch rel {
		case 3:
			sockets++
		case 0:
			cores++
			if size >= 32 {
				groups := int(binary.LittleEndian.Uint16(r[30:]))
				for i := 0; i < groups && 32+16*i+8 <= size; i++ {
					threads += bits.OnesCount64(binary.LittleEndian.Uint64(r[32+16*i:]))
				}
			}
		}
		b = b[size:]
	}
	return
}

func processor(h host, _ inputs) (map[string]any, error) {
	raw, err := h.CPUs()
	if err != nil {
		return nil, err
	}
	sockets, cores, threads := cpuCounts(raw)
	f := map[string]any{"processor_count": sockets, "processor_cores": cores, "processor_vcpus": threads}
	if cores > 0 {
		f["processor_threads_per_core"] = threads / cores
	}
	const cpu0 = `HARDWARE\DESCRIPTION\System\CentralProcessor\0`
	name, _ := h.Reg(cpu0, "ProcessorNameString")
	vendor, _ := h.Reg(cpu0, "VendorIdentifier")
	f["processor"] = []string{vendor, strings.TrimSpace(name)}
	return f, nil
}

func interfaces(h host, _ inputs) (map[string]any, error) {
	list, err := h.Adapters()
	if err != nil {
		return nil, err
	}
	ifs, v4, v6 := []any{}, []string{}, []string{}
	var def map[string]any
	best := ^uint32(0)
	for _, a := range list {
		addrs, gws, dns := []string{}, []string{}, []string{}
		for _, p := range a.Addrs {
			addrs = append(addrs, p.String())
			if a.IfType == 24 { // the loopback interface
				continue
			}
			if p.Addr().Is4() {
				v4 = append(v4, p.Addr().String())
			} else {
				v6 = append(v6, p.Addr().String())
			}
		}
		var gw4 string
		for _, g := range a.Gateways {
			gws = append(gws, g.String())
			if g.Is4() && gw4 == "" {
				gw4 = g.String()
			}
		}
		for _, d := range a.DNS {
			dns = append(dns, d.String())
		}
		ifs = append(ifs, map[string]any{"interface_name": a.Name, "description": a.Description, "macaddress": a.MAC,
			"mtu": a.MTU, "interface_index": a.Index, "up": a.Up, "dhcp": a.DHCP, "dns_domain": a.DNSSuffix,
			"addresses": addrs, "gateways": gws, "dns_servers": dns})
		// The default route's interface: up, with an IPv4 gateway and the lowest metric.
		if a.Up && gw4 != "" && a.Metric4 < best {
			for _, p := range a.Addrs {
				if p.Addr().Is4() {
					best = a.Metric4
					def = map[string]any{"address": p.Addr().String(), "prefix": strconv.Itoa(p.Bits()), "gateway": gw4,
						"interface": a.Name, "interface_index": a.Index, "macaddress": a.MAC, "mtu": a.MTU}
					break
				}
			}
		}
	}
	f := map[string]any{"interfaces": ifs, "all_ipv4_addresses": v4, "all_ipv6_addresses": v6}
	if def != nil {
		f["default_ipv4"], f["default_gateway"] = def, def["gateway"]
	}
	return f, nil
}

func domain(h host, _ inputs) (map[string]any, error) {
	j, err := h.Join()
	if err != nil {
		return nil, err
	}
	v := h.Version()
	member := j.Status == 3
	role := map[byte]string{1: "Stand-alone workstation", 3: "Stand-alone server"}[v.ProductType]
	switch {
	case v.ProductType == 2:
		role = "Domain controller"
	case member && v.ProductType == 1:
		role = "Member workstation"
	case member:
		role = "Member server"
	}
	f := map[string]any{"windows_domain_member": member, "windows_domain_role": role, "windows_domain": j.Name}
	if n, err := h.Names(); err == nil && member && n.DNSDomain != "" {
		f["windows_domain"] = n.DNSDomain // the DNS name rather than the NetBIOS one
	}
	return f, nil
}

// hypervisors map words in the firmware's system maker, product or BIOS version to a virtualization type.
var hypervisors = []struct{ word, typ string }{
	{"vmware", "VMware"}, {"virtualbox", "virtualbox"}, {"innotek", "virtualbox"}, {"qemu", "kvm"}, {"kvm", "kvm"},
	{"bochs", "bochs"}, {"xen", "xen"}, {"hvm domu", "xen"}, {"amazon ec2", "amazon"}, {"google compute engine", "gce"},
	{"parallels", "parallels"}, {"openstack", "openstack"},
}

func virtual(h host, _ inputs) (map[string]any, error) {
	raw, err := h.Firmware()
	if err != nil {
		return nil, err
	}
	s := smbios.Parse(raw)
	typ, role := "", "NA"
	text := strings.ToLower(strings.Join([]string{s["systemManufacturer"], s["systemProduct"], s["biosVersion"], s["biosVendor"]}, " "))
	switch {
	case s["systemManufacturer"] == "Microsoft Corporation" && s["systemProduct"] == "Virtual Machine":
		typ = "hyperv"
	default:
		for _, v := range hypervisors {
			if strings.Contains(text, v.word) {
				typ = v.typ
				break
			}
		}
	}
	if typ != "" {
		role = "guest"
	} else if _, ok := h.Reg(`SYSTEM\CurrentControlSet\Services\vmms`, "ImagePath"); ok {
		typ, role = "hyperv", "host" // the Hyper-V management service is installed
	}
	if typ == "" {
		task.Debug("No hypervisor found in the firmware facts: " + text)
	}
	return map[string]any{"virtualization_type": typ, "virtualization_role": role}, nil
}
