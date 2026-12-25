// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/smbios"
)

// fake is a Windows machine; calls counts every read, slow makes one collector's read hang.
type fake struct {
	reg      map[string]string // "path\name"
	ver      osVersion
	env      []string
	adapters []adapter
	join     joinInfo
	smbios   []byte
	cpus     []byte
	fail     error
	slow     chan struct{}
	calls    int
}

func (f *fake) Names() (names, error) {
	f.calls++
	return names{"minzo-pc", "corp.example", "minzo-pc.corp.example", "MINZO-PC"}, f.fail
}
func (f *fake) Version() osVersion { f.calls++; return f.ver }
func (f *fake) Reg(p, n string) (string, bool) {
	f.calls++
	v, ok := f.reg[p+`\`+n]
	return v, ok
}
func (f *fake) Memory() (memory, error) {
	f.calls++
	if f.slow != nil {
		<-f.slow
	}
	return memory{16 << 30, 4 << 30, 20 << 30, 10 << 30}, f.fail
}
func (f *fake) CPUs() ([]byte, error)        { f.calls++; return f.cpus, f.fail }
func (f *fake) Firmware() ([]byte, error)    { f.calls++; return f.smbios, f.fail }
func (f *fake) Adapters() ([]adapter, error) { f.calls++; return f.adapters, f.fail }
func (f *fake) Uptime() time.Duration        { f.calls++; return 90 * time.Minute }
func (f *fake) Now() time.Time {
	f.calls++
	return time.Date(2026, 12, 25, 10, 30, 0, 0, time.UTC)
}
func (f *fake) Environ() []string { f.calls++; return f.env }
func (f *fake) User() (userInfo, error) {
	f.calls++
	return userInfo{"mzagent", "MINZO-PC", "S-1-5-21-1-2-3-1001", `C:\Users\mzagent`}, f.fail
}
func (f *fake) Join() (joinInfo, error) { f.calls++; return f.join, f.fail }

// cpuRecord is one GetLogicalProcessorInformationEx record: a core with one group mask, or a package.
func cpuRecord(rel uint32, mask uint64) []byte {
	b := make([]byte, 48)
	binary.LittleEndian.PutUint32(b, rel)
	binary.LittleEndian.PutUint32(b[4:], 48)
	binary.LittleEndian.PutUint16(b[30:], 1)
	binary.LittleEndian.PutUint64(b[32:], mask)
	return b
}

func smbiosSystem(maker, product string) []byte {
	f := make([]byte, 0x1B-4)
	f[0], f[1] = 1, 2
	b := append([]byte{1, 0x1B, 0, 0}, f...)
	b = append(append(append(b, maker...), 0), product...)
	b = append(b, 0, 0)
	h := make([]byte, 8)
	binary.LittleEndian.PutUint32(h[4:], uint32(len(b)))
	return append(h, b...)
}

func newFake() *fake {
	cpus := append(append(cpuRecord(3, 0xF), cpuRecord(0, 0x3)...), cpuRecord(0, 0xC)...)
	return &fake{
		ver: osVersion{10, 0, 26300, 1},
		reg: map[string]string{
			currentVersion + `\ProductName`: "Windows 10 Pro", currentVersion + `\UBR`: "7309",
			currentVersion + `\EditionID`: "Professional", currentVersion + `\DisplayVersion`: "25H2",
			currentVersion + `\InstallDate`: "1767225600", currentVersion + `\ProductId`: "00330-80000-00000-AA123",
			sessionEnv + `\PROCESSOR_ARCHITECTURE`:                               "AMD64",
			`SOFTWARE\Microsoft\PowerShell\3\PowerShellEngine\PowerShellVersion`: "5.1.26100.1",
			`HARDWARE\DESCRIPTION\System\CentralProcessor\0\ProcessorNameString`: "  Minzo CPU 9000 ",
			`HARDWARE\DESCRIPTION\System\CentralProcessor\0\VendorIdentifier`:    "GenuineMinzo",
		},
		env: []string{"PATH=C:\\Windows", "=C:=C:\\work", "MZ_SECRET_TOKEN=hunter2", "MY_TOKEN=hunter2", "mz_secret_lower=s3cret",
			"COPY=s3cret", "EMPTY=", "MZ_SECRET_EMPTY=", "MZ_CONNECTION_GIT_AUTH_PASSWORD=pw", "OTHER=p-w2", "CONN=Server=db;Password=hunter2;"},
		adapters: []adapter{
			{Name: "Loopback Pseudo-Interface 1", IfType: 24, Up: true, Addrs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/8")}},
			{Name: "Wi-Fi", MAC: "AA:BB:CC:DD:EE:FF", MTU: 1500, Index: 12, Up: true, Metric4: 50, DHCP: true,
				Addrs:    []netip.Prefix{netip.MustParsePrefix("fe80::1/64"), netip.MustParsePrefix("192.168.1.20/24")},
				Gateways: []netip.Addr{netip.MustParseAddr("fe80::ff"), netip.MustParseAddr("192.168.1.1")},
				DNS:      []netip.Addr{netip.MustParseAddr("192.168.1.1")}},
			{Name: "Ethernet", Index: 7, Up: true, Metric4: 25, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.5/16")},
				Gateways: []netip.Addr{netip.MustParseAddr("10.0.0.1")}},
			{Name: "Down", Index: 9, Up: false, Metric4: 1, Addrs: []netip.Prefix{netip.MustParsePrefix("172.16.0.5/24")},
				Gateways: []netip.Addr{netip.MustParseAddr("172.16.0.1")}},
		},
		join:   joinInfo{"CORP", 3},
		smbios: smbiosSystem("Microsoft Corporation", "Virtual Machine"),
		cpus:   cpus,
	}
}

var unescape = strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")

func capture(t *testing.T, f *fake, in map[string]string) (error, map[string]string, string, map[string]any) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	base := map[string]string{"factPath": t.TempDir()}
	for k, v := range in {
		base[k] = v
	}
	for _, k := range []string{"gatherSubset", "gatherTimeout", "filter", "factPath"} {
		t.Setenv("INPUT_"+task.EnvName(k), base[k])
	}
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = os.Stdout }()
	err := run(f)
	outs, logs := map[string]string{}, ""
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[k] = unescape.Replace(v)
		} else if line != "" {
			logs += line + "\n"
		}
	}
	var res map[string]any
	if b, rerr := os.ReadFile(outs["resultFile"]); rerr == nil {
		if err := json.Unmarshal(b, &res); err != nil {
			t.Fatal(err)
		}
	}
	return err, outs, logs, res
}

func TestAll(t *testing.T) {
	err, outs, logs, f := capture(t, newFake(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"distribution": "Windows 11 Pro", "distributionVersion": "10.0.26300.7309", "kernel": "10.0.26300.7309",
		"architecture": "x86_64", "hostname": "minzo-pc", "fqdn": "minzo-pc.corp.example", "defaultIpv4": "10.0.0.5"}
	for k, v := range want {
		if outs[k] != v {
			t.Errorf("output %s = %q, want %q", k, outs[k], v)
		}
	}
	for k, v := range map[string]any{"os_family": "Windows", "os_product_type": "workstation", "os_display_version": "25H2",
		"os_install_date": "2026-01-01T00:00:00Z", "powershell_version": "5.1.26100.1", "uptime_seconds": 5400.0,
		"lastboot": "2026-12-25T09:00:00Z", "memtotal_mb": 16384.0, "memfree_mb": 4096.0, "swaptotal_mb": 4096.0,
		"processor_count": 1.0, "processor_cores": 2.0, "processor_vcpus": 4.0, "processor_threads_per_core": 2.0,
		"virtualization_type": "hyperv", "virtualization_role": "guest", "windows_domain": "corp.example",
		"windows_domain_member": true, "windows_domain_role": "Member workstation", "user_id": "mzagent",
		"default_gateway": "10.0.0.1", "system_vendor": "Microsoft Corporation", "product_name": "Virtual Machine"} {
		if f[k] != v {
			t.Errorf("fact %s = %#v, want %#v", k, f[k], v)
		}
	}
	if p := f["processor"].([]any); p[0] != "GenuineMinzo" || p[1] != "Minzo CPU 9000" {
		t.Errorf("processor %v", p)
	}
	if v4 := f["all_ipv4_addresses"].([]any); len(v4) != 3 || v4[0] != "192.168.1.20" {
		t.Errorf("all_ipv4_addresses %v (the loopback is left out)", v4)
	}
	if ifs := f["interfaces"].([]any); len(ifs) != 4 {
		t.Errorf("interfaces %v", ifs)
	}
	if !strings.Contains(logs, "Gathered") || strings.Contains(logs, "type=warning") {
		t.Errorf("logs %q", logs)
	}
}

func TestEnvLeavesOutSecrets(t *testing.T) {
	_, _, _, f := capture(t, newFake(), map[string]string{"gatherSubset": "!all,!min,env"})
	env := f["env"].(map[string]any)
	for _, k := range []string{"MZ_SECRET_TOKEN", "MY_TOKEN", "mz_secret_lower", "COPY", "MZ_CONNECTION_GIT_AUTH_PASSWORD", "CONN", ""} {
		if _, ok := env[k]; ok {
			t.Errorf("env has %q", k)
		}
	}
	for _, k := range []string{"PATH", "EMPTY", "MZ_SECRET_EMPTY", "OTHER"} {
		if _, ok := env[k]; !ok {
			t.Errorf("env lacks %q", k)
		}
	}
	if len(f) != 2 { // env and gather_subset
		t.Errorf("facts %v", f)
	}
}

func TestSubsets(t *testing.T) {
	for _, tc := range []struct {
		subset      string
		has, hasnot []string
	}{
		{"min", []string{"os_name", "env", "local", "powershell_version", "user_id"}, []string{"memtotal_mb", "interfaces", "virtualization_type"}},
		{"all,!hardware", []string{"interfaces", "virtualization_type"}, []string{"memtotal_mb", "bios_version", "processor"}},
		{"!all", []string{"os_name"}, []string{"interfaces"}},
		{"!all,network", []string{"interfaces", "windows_domain", "os_name"}, []string{"memtotal_mb"}},
		{"!min,memory", []string{"memtotal_mb"}, []string{"os_name", "env"}},
		{"hardware,!processor", []string{"memtotal_mb", "bios_date"}, []string{"processor"}},
		{"facter", []string{"os_name"}, []string{"interfaces"}},
	} {
		_, _, _, f := capture(t, newFake(), map[string]string{"gatherSubset": tc.subset})
		for _, k := range tc.has {
			if _, ok := f[k]; !ok {
				t.Errorf("%s: no %s", tc.subset, k)
			}
		}
		for _, k := range tc.hasnot {
			if _, ok := f[k]; ok {
				t.Errorf("%s: has %s", tc.subset, k)
			}
		}
	}
}

func TestFilter(t *testing.T) {
	_, outs, _, f := capture(t, newFake(), map[string]string{"filter": "distribution*,all_ipv4_addresses"})
	if len(f) != 4 || f["all_ipv4_addresses"] == nil || outs["hostname"] != "minzo-pc" {
		t.Fatalf("facts %v, outputs %v", f, outs)
	}
}

func TestLocal(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "app.json"), []byte("\ufeff{\"role\":\"web\",\"ports\":[80]}"), 0o644)
	os.WriteFile(filepath.Join(dir, "site.ini"), []byte("[main]\nName = Minzo\nzone: a\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "bad.fact"), []byte("not json\nnor ini"), 0o644)
	os.WriteFile(filepath.Join(dir, "run.ps1"), []byte("Write-Output INJECTED"), 0o644)
	os.Mkdir(filepath.Join(dir, "sub.json"), 0o755)
	_, _, logs, f := capture(t, newFake(), map[string]string{"gatherSubset": "!all,!min,local", "factPath": dir})
	l := f["local"].(map[string]any)
	if l["app"].(map[string]any)["role"] != "web" || l["site"].(map[string]any)["main"].(map[string]any)["name"] != "Minzo" {
		t.Fatalf("local %v", l)
	}
	if !strings.HasPrefix(l["bad"].(string), "error loading fact") || !strings.Contains(logs, "type=warning") {
		t.Fatalf("bad file: %v, %q", l["bad"], logs)
	}
	if _, ok := l["run"]; ok || len(l) != 3 {
		t.Fatalf("a script or folder was read: %v", l)
	}
	_, _, _, f = capture(t, newFake(), map[string]string{"gatherSubset": "!all,!min,local", "factPath": filepath.Join(dir, "missing")})
	if l := f["local"].(map[string]any); len(l) != 0 {
		t.Fatalf("a missing folder gave %v", l)
	}
}

func TestFailingReadsAreLeftOut(t *testing.T) {
	fk := newFake()
	fk.fail = errors.New("Access is denied.")
	err, outs, logs, f := capture(t, fk, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f["memtotal_mb"]; ok || f["os_name"] != "Windows 11 Pro" || outs["hostname"] != "" {
		t.Fatalf("facts %v", f)
	}
	// platform, user, bios, memory, processor, interfaces, windows_domain, virtual
	if n := strings.Count(logs, "type=warning"); n != 8 {
		t.Fatalf("%d warnings: %q", n, logs)
	}
}

func TestTimeout(t *testing.T) {
	fk := newFake()
	fk.slow = make(chan struct{})
	defer close(fk.slow)
	_, _, logs, f := capture(t, fk, map[string]string{"gatherSubset": "!all,!min,memory", "gatherTimeout": "1"})
	if _, ok := f["memtotal_mb"]; ok || !strings.Contains(logs, "longer than gatherTimeout") {
		t.Fatalf("facts %v, logs %q", f, logs)
	}
}

func TestVirtualAndRoles(t *testing.T) {
	for _, tc := range []struct{ maker, product, typ, role string }{
		{"VMware, Inc.", "VMware20,1", "VMware", "guest"},
		{"innotek GmbH", "VirtualBox", "virtualbox", "guest"},
		{"QEMU", "Standard PC (Q35 + ICH9, 2009)", "kvm", "guest"},
		{"Amazon EC2", "m5.large", "amazon", "guest"},
		{"Minzo Machines", "Desk 1", "", "NA"},
	} {
		fk := newFake()
		fk.smbios = smbiosSystem(tc.maker, tc.product)
		_, _, _, f := capture(t, fk, map[string]string{"gatherSubset": "!all,!min,virtual"})
		if f["virtualization_type"] != tc.typ || f["virtualization_role"] != tc.role {
			t.Errorf("%s %s: %v %v", tc.maker, tc.product, f["virtualization_type"], f["virtualization_role"])
		}
	}
	fk := newFake()
	fk.smbios = smbiosSystem("Minzo Machines", "Server 1")
	fk.reg[`SYSTEM\CurrentControlSet\Services\vmms\ImagePath`] = `C:\Windows\system32\vmms.exe`
	if _, _, _, f := capture(t, fk, map[string]string{"gatherSubset": "virtual"}); f["virtualization_role"] != "host" {
		t.Errorf("a Hyper-V host: %v", f["virtualization_role"])
	}
	for _, tc := range []struct {
		pt     byte
		status uint32
		role   string
		member bool
	}{{1, 2, "Stand-alone workstation", false}, {3, 2, "Stand-alone server", false}, {3, 3, "Member server", true}, {2, 3, "Domain controller", true}} {
		fk := newFake()
		fk.ver.ProductType, fk.join = tc.pt, joinInfo{"WORKGROUP", tc.status}
		_, _, _, f := capture(t, fk, map[string]string{"gatherSubset": "!all,!min,windows_domain"})
		if f["windows_domain_role"] != tc.role || f["windows_domain_member"] != tc.member {
			t.Errorf("product type %d, join %d: %v", tc.pt, tc.status, f)
		}
		if !tc.member && f["windows_domain"] != "WORKGROUP" {
			t.Errorf("a workgroup machine: %v", f["windows_domain"])
		}
	}
}

func TestCPUCounts(t *testing.T) {
	b := append(cpuRecord(3, 0), cpuRecord(3, 0)...) // two sockets
	for i := 0; i < 4; i++ {
		b = append(b, cpuRecord(0, 1<<i)...) // four cores, one thread each
	}
	b = append(b, cpuRecord(2, 0xFF)...) // a cache record counts for nothing
	if s, c, th := cpuCounts(b); s != 2 || c != 4 || th != 4 {
		t.Fatalf("counts %d %d %d", s, c, th)
	}
	// A record with a bad size stops the reading.
	bad := cpuRecord(0, 1)
	binary.LittleEndian.PutUint32(bad[4:], 4096)
	if s, c, _ := cpuCounts(append(cpuRecord(3, 0), bad...)); s != 1 || c != 0 {
		t.Fatalf("bad record: %d %d", s, c)
	}
}

func FuzzParsers(f *testing.F) {
	f.Add(cpuRecord(0, 3))
	f.Add(smbiosSystem("a", "b"))
	f.Fuzz(func(t *testing.T, b []byte) {
		cpuCounts(b)
		smbios.Parse(b)
	})
}
