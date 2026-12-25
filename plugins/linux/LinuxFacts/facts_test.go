// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

var fixture = map[string]string{
	"etc/os-release":                   "PRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\nNAME=\"Debian GNU/Linux\"\nVERSION_ID=\"13\"\nVERSION_CODENAME=trixie\nID=debian\n",
	"etc/debian_version":               "13.2\n",
	"etc/machine-id":                   "0123abcd\n",
	"etc/resolv.conf":                  "# made by hand\nnameserver 10.0.0.2\nnameserver 10.0.0.3\nsearch a.example b.example\noptions ndots:2 rotate\n",
	"etc/passwd":                       "root:x:0:0:root:/root:/bin/bash\nagent:x:1000:1001:Agent,,,:/home/agent:/bin/sh\n",
	"etc/ssh/ssh_host_ed25519_key.pub": "ssh-ed25519 AAAAC3Nza host\n",
	"proc/cmdline":                     "BOOT_IMAGE=/vmlinuz root=UUID=abc ro console=tty0 console=ttyS0\n",
	"proc/meminfo":                     "MemTotal:        8192000 kB\nMemFree:         2048000 kB\nBuffers:          102400 kB\nCached:          1024000 kB\nSwapCached:            0 kB\nSwapTotal:       1024000 kB\nSwapFree:         512000 kB\n",
	"proc/cpuinfo":                     "processor\t: 0\nvendor_id\t: GenuineIntel\nmodel name\t: Test CPU\nphysical id\t: 0\nsiblings\t: 2\ncpu cores\t: 1\n\nprocessor\t: 1\nvendor_id\t: GenuineIntel\nmodel name\t: Test CPU\nphysical id\t: 0\nsiblings\t: 2\ncpu cores\t: 1\n",
	"proc/uptime":                      "12345.67 100.00\n",
	"proc/self/mounts":                 "/dev/sda1 / ext4 rw,relatime 0 0\nproc /proc proc rw 0 0\n/dev/sdb1 /mnt/my\\040disk xfs rw 0 0\ntmpfs /run tmpfs rw 0 0\n",
	"proc/1/comm":                      "systemd\n",
	"proc/sys/crypto/fips_enabled":     "0\n",
	"proc/net/route": "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"wlan0\t00000000\t0101A8C0\t0003\t0\t0\t600\t00000000\t0\t0\t0\n" +
		"eth0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"eth0\t0001A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n",
	"proc/net/ipv6_route": "00000000000000000000000000000000 00 00000000000000000000000000000000 00 fe800000000000000000000000000001 00000400 00000001 00000000 00450003 eth0\n" +
		"20010db8000000000000000000000000 40 00000000000000000000000000000000 00 00000000000000000000000000000000 00000100 00000001 00000000 00000001 eth0\n",
	"sys/class/net/eth0/type":        "1\n",
	"sys/class/net/eth0/flags":       "0x1103\n",
	"sys/class/net/br0/bridge/x":     "",
	"sys/class/dmi/id/product_name":  "KVM\n",
	"sys/class/dmi/id/sys_vendor":    "QEMU\n",
	"sys/kernel/security/apparmor/x": "",
	"usr/bin/apt-get":                "",
	"usr/bin/rpm":                    "",
	"dev/sda1":                       "",
	".dockerenv":                     "",
	"etc/minzo/facts.d/a.fact":       `{"role": "web", "port": 8080}`,
	"etc/minzo/facts.d/b.fact":       "[db]\nName = main\nport: 5432\n; comment\n",
	"etc/minzo/facts.d/bad.fact":     "not json or ini\n",
	"etc/minzo/facts.d/c.fact":       "#!/bin/sh\n",
	"etc/minzo/facts.d/skip.txt":     "{}",
}

// fakeHost builds the fixture under a new folder and a host whose calls are fakes; execs records
// the executable fact files run.
func fakeHost(t testing.TB) (host, *[]string) {
	t.Helper()
	root := t.TempDir()
	for p, c := range fixture {
		full := filepath.Join(root, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	os.Chmod(filepath.Join(root, "etc/minzo/facts.d/c.fact"), 0o755)
	os.MkdirAll(filepath.Join(root, "dev/disk/by-uuid"), 0o755)
	os.Symlink("../../sda1", filepath.Join(root, "dev/disk/by-uuid/1111-2222")) // may fail on Windows: uuid stays N/A
	execs := &[]string{}
	pfx := func(s string) netip.Prefix { return netip.MustParsePrefix(s) }
	return host{
		root:  root,
		uname: func() (uts, error) { return uts{"Linux", "web1", "6.12.0-1-amd64", "#1 SMP Debian", "x86_64"}, nil },
		statfs: func(string) (fsStat, error) {
			return fsStat{bsize: 4096, blocks: 1000, bfree: 400, bavail: 300, files: 100, ffree: 60}, nil
		},
		ifaces: func() ([]iface, error) {
			return []iface{
				{name: "lo", mtu: 65536, up: true, loopback: true, addrs: []netip.Prefix{pfx("127.0.0.1/8"), pfx("::1/128")}},
				{name: "eth0", mtu: 1500, mac: "52:54:00:12:34:56", up: true, addrs: []netip.Prefix{pfx("192.168.1.10/24"),
					pfx("192.168.1.11/24"), pfx("2001:db8::10/64"), pfx("fe80::5054:ff:fe12:3456/64")}},
				{name: "br-0", mtu: 1500, mac: "02:42:00:00:00:01"},
			}, nil
		},
		now: func() time.Time { return time.Date(2026, 12, 25, 10, 20, 30, 123456000, time.UTC) },
		environ: func() []string {
			return []string{"PATH=/usr/bin", "MZ_SECRET_DEPLOYTOKEN=s3cret", "TOKEN=s3cret", "MZ_CONNECTION_X_AUTH_PASSWORD=pw",
				"OTHER=pw", "EMPTY=", "MZ_VAR_A=1", "DB_URL=postgres://app:s3cret@db"}
		},
		ids:  func() (int, int, int, int) { return 1000, 1000, 1001, 1001 },
		fqdn: func(context.Context, string) string { return "web1.example.com" },
		exec: func(_ context.Context, p string) ([]byte, error) {
			*execs = append(*execs, filepath.Base(p))
			return []byte(`{"from": "exec"}`), nil
		},
		nproc: func() int { return 2 },
	}, execs
}

func gatherWith(t *testing.T, h host, env map[string]string) map[string]any {
	t.Helper()
	task.Out = io.Discard
	for k, v := range env {
		t.Setenv("INPUT_"+k, v)
	}
	in, err := readInputs()
	if err != nil {
		t.Fatal(err)
	}
	// Round trip through JSON, so the test sees what a later step reads.
	b, err := json.Marshal(gather(h, in))
	if err != nil {
		t.Fatal(err)
	}
	var f map[string]any
	json.Unmarshal(b, &f)
	return f
}

func get(f map[string]any, keys ...string) any {
	var v any = f
	for _, k := range keys {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

// An interface named like a fact gathered before it keeps that fact as it is.
func TestInterfaceNamedLikeAFact(t *testing.T) {
	h, _ := fakeHost(t)
	h.ifaces = func() ([]iface, error) { return []iface{{name: "hostname", mtu: 1500, up: true}}, nil }
	f := gatherWith(t, h, map[string]string{"GATHERSUBSET": "all"})
	if f["hostname"] != "web1" || !slices.Contains(f["interfaces"].([]any), any("hostname")) {
		t.Errorf("hostname = %v, interfaces = %v", f["hostname"], f["interfaces"])
	}
}

func TestAllFacts(t *testing.T) {
	h, execs := fakeHost(t)
	f := gatherWith(t, h, nil)
	want := map[string]any{
		"distribution": "Debian", "distribution_version": "13.2", "distribution_major_version": "13",
		"distribution_release": "trixie", "os_family": "Debian", "system": "Linux", "kernel": "6.12.0-1-amd64",
		"kernel_version": "#1 SMP Debian", "architecture": "x86_64", "machine": "x86_64", "hostname": "web1",
		"nodename": "web1", "fqdn": "web1.example.com", "domain": "example.com", "machine_id": "0123abcd",
		"userspace_bits": "64", "service_mgr": "systemd", "pkg_mgr": "apt", "fips": false,
		"user_id": "agent", "user_uid": 1000.0, "user_gid": 1001.0, "user_dir": "/home/agent", "user_shell": "/bin/sh",
		"user_gecos": "Agent,,,", "effective_user_id": 1000.0, "real_group_id": 1001.0,
		"memtotal_mb": 8000.0, "memfree_mb": 2000.0, "swaptotal_mb": 1000.0, "swapfree_mb": 500.0,
		"processor_count": 1.0, "processor_cores": 1.0, "processor_threads_per_core": 2.0, "processor_vcpus": 2.0,
		"processor_nproc": 2.0, "uptime_seconds": 12345.0, "product_name": "KVM", "system_vendor": "QEMU", "bios_vendor": "NA",
		"ssh_host_key_ed25519_public": "AAAAC3Nza", "ssh_host_key_ed25519_public_keytype": "ssh-ed25519",
		"virtualization_type": "docker", "virtualization_role": "guest",
		"all_ipv4_addresses":        []any{"192.168.1.10", "192.168.1.11"},
		"all_ipv6_addresses":        []any{"2001:db8::10", "fe80::5054:ff:fe12:3456"},
		"interfaces":                []any{"lo", "eth0", "br-0"},
		"virtualization_tech_guest": []any{"docker", "kvm"}, "virtualization_tech_host": []any{},
		"gather_subset": []any{"all"},
	}
	for k, w := range want {
		if !reflect.DeepEqual(f[k], w) {
			t.Errorf("%s = %#v, want %#v", k, f[k], w)
		}
	}
	checks := []struct {
		keys []string
		want any
	}{
		{[]string{"memory_mb", "nocache", "free"}, 3100.0},
		{[]string{"memory_mb", "real", "used"}, 6000.0},
		{[]string{"memory_mb", "swap", "used"}, 500.0},
		{[]string{"date_time", "date"}, "2026-12-25"},
		{[]string{"date_time", "weekday"}, "Friday"},
		{[]string{"date_time", "weekday_number"}, "5"},
		{[]string{"date_time", "weeknumber"}, "51"},
		{[]string{"date_time", "iso8601"}, "2026-12-25T10:20:30Z"},
		{[]string{"date_time", "iso8601_micro"}, "2026-12-25T10:20:30.123456Z"},
		{[]string{"date_time", "iso8601_basic_short"}, "20261225T102030"},
		{[]string{"date_time", "tz_offset"}, "+0000"},
		{[]string{"dns", "nameservers"}, []any{"10.0.0.2", "10.0.0.3"}},
		{[]string{"dns", "search"}, []any{"a.example", "b.example"}},
		{[]string{"dns", "options", "ndots"}, "2"},
		{[]string{"dns", "options", "rotate"}, true},
		{[]string{"cmdline", "console"}, "ttyS0"},
		{[]string{"cmdline", "ro"}, true},
		{[]string{"proc_cmdline", "console"}, []any{"tty0", "ttyS0"}},
		{[]string{"selinux", "status"}, "disabled"},
		{[]string{"apparmor", "status"}, "enabled"},
		{[]string{"env", "PATH"}, "/usr/bin"},
		{[]string{"env", "EMPTY"}, ""},
		{[]string{"env", "TOKEN"}, nil},
		{[]string{"env", "MZ_SECRET_DEPLOYTOKEN"}, nil},
		{[]string{"env", "OTHER"}, nil},
		{[]string{"env", "DB_URL"}, nil},
		{[]string{"local", "a", "port"}, 8080.0},
		{[]string{"local", "b", "db", "name"}, "main"},
		{[]string{"local", "b", "db", "port"}, "5432"},
		{[]string{"local", "c", "from"}, "exec"},
		{[]string{"local", "skip"}, nil},
		{[]string{"eth0", "ipv4", "address"}, "192.168.1.10"},
		{[]string{"eth0", "ipv4", "broadcast"}, "192.168.1.255"},
		{[]string{"eth0", "ipv4", "netmask"}, "255.255.255.0"},
		{[]string{"eth0", "ipv4", "network"}, "192.168.1.0"},
		{[]string{"eth0", "type"}, "ether"},
		{[]string{"eth0", "promisc"}, true},
		{[]string{"lo", "type"}, "loopback"},
		{[]string{"lo", "ipv6"}, []any{map[string]any{"address": "::1", "prefix": "128", "scope": "host"}}},
		{[]string{"br_0", "type"}, "unknown"},
		{[]string{"default_ipv4", "gateway"}, "192.168.1.1"},
		{[]string{"default_ipv4", "interface"}, "eth0"},
		{[]string{"default_ipv4", "address"}, "192.168.1.10"},
		{[]string{"default_ipv4", "macaddress"}, "52:54:00:12:34:56"},
		{[]string{"default_ipv6", "gateway"}, "fe80::1"},
		{[]string{"default_ipv6", "address"}, "2001:db8::10"},
		{[]string{"default_ipv6", "scope"}, "global"},
	}
	for _, c := range checks {
		if got := get(f, c.keys...); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s = %#v, want %#v", strings.Join(c.keys, "."), got, c.want)
		}
	}
	if s, _ := get(f, "local", "bad").(string); !strings.HasPrefix(s, "error loading fact - ") {
		t.Errorf("local.bad = %q, want an error text", s)
	}
	if !slices.Equal(*execs, []string{"c.fact"}) {
		t.Errorf("ran %q, want only the executable c.fact", *execs)
	}
	mounts, _ := f["mounts"].([]any)
	if len(mounts) != 2 {
		t.Fatalf("mounts %v, want / and /mnt/my disk", mounts)
	}
	m0, m1 := mounts[0].(map[string]any), mounts[1].(map[string]any)
	if m0["mount"] != "/" || m0["size_total"] != 4096000.0 || m0["size_available"] != 1228800.0 || m0["block_used"] != 600.0 || m0["inode_used"] != 40.0 {
		t.Errorf("mount / = %v", m0)
	}
	if m1["mount"] != "/mnt/my disk" || m1["uuid"] != "N/A" {
		t.Errorf("second mount = %v", m1)
	}
	if u := m0["uuid"]; u != "1111-2222" && u != "N/A" {
		t.Errorf("uuid of /dev/sda1 = %v", u)
	}
}

func TestSubsets(t *testing.T) {
	all := groups["all"]
	minus := func(drop ...string) []string {
		return slices.DeleteFunc(slices.Clone(all), func(s string) bool { return slices.Contains(drop, s) })
	}
	plus := func(add ...string) []string { return append(slices.Clone(minimal), add...) }
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{"", all},
		{"all", all},
		{"min", minimal},
		{"network", plus("network")},
		{" network , virtual ", plus("network", "virtual")},
		{"!hardware", minus("hardware", "mounts")},
		{"all,!hardware", minus("hardware", "mounts")},
		{"!all", minimal},
		{"!all,!min", nil},
		{"!all,network", plus("network")},
		{"!min", []string{"hardware", "mounts", "network", "virtual"}},
		{"hardware,!mounts", plus("hardware")},
		{"ohai", minimal},
		{"!facter", all},
		{"python,!python", minimal},
		{"!env", minus("env")},
		{"!all,!min,distribution", []string{"distribution"}},
	} {
		t.Run(tc.in, func(t *testing.T) {
			t.Setenv("INPUT_GATHERSUBSET", tc.in)
			in, err := readInputs()
			if err != nil {
				t.Fatal(err)
			}
			if got, want := slices.Sorted(maps.Keys(in.collect)), slices.Sorted(slices.Values(tc.want)); !slices.Equal(got, want) {
				t.Fatalf("collect %v, want %v", got, want)
			}
		})
	}
}

// Only the collectors asked for run: no fact file runs without local, no interfaces without network.
func TestSubsetLimitsWork(t *testing.T) {
	h, execs := fakeHost(t)
	f := gatherWith(t, h, map[string]string{"GATHERSUBSET": "!all,!min,distribution"})
	if len(f) != 6 || f["distribution"] != "Debian" || len(*execs) != 0 {
		t.Fatalf("facts %v, execs %v", f, *execs)
	}
}

func TestFilterAndOutputs(t *testing.T) {
	h, _ := fakeHost(t)
	var out strings.Builder
	task.Out = &out
	dir := t.TempDir()
	t.Setenv("MZ_TEMP", dir)
	t.Setenv("INPUT_FILTER", "distribution*,all_ipv4_addresses")
	if err := run(h); err != nil {
		t.Fatal(err)
	}
	for _, o := range []string{"distribution]Debian", "distributionVersion]13.2", "kernel]6.12.0-1-amd64", "architecture]x86_64",
		"hostname]web1", "fqdn]web1.example.com", "defaultIpv4]192.168.1.10", "resultFile]"} {
		if !strings.Contains(out.String(), "variable="+strings.Replace(o, "]", ";isOutput=true]", 1)) {
			t.Errorf("no output %s in\n%s", o, out.String())
		}
	}
	m, _ := filepath.Glob(filepath.Join(dir, "LinuxFacts-*.json"))
	if len(m) != 1 {
		t.Fatalf("result files %v", m)
	}
	b, _ := os.ReadFile(m[0])
	var f map[string]any
	json.Unmarshal(b, &f)
	keys := slices.Sorted(maps.Keys(f))
	if want := []string{"all_ipv4_addresses", "distribution", "distribution_major_version", "distribution_release", "distribution_version"}; !slices.Equal(keys, want) {
		t.Fatalf("filtered keys %v, want %v", keys, want)
	}
}

// A slow mount or name lookup is left out after gatherTimeout, with a warning.
func TestTimeout(t *testing.T) {
	h, _ := fakeHost(t)
	block := make(chan struct{})
	defer close(block)
	h.statfs = func(p string) (fsStat, error) {
		if strings.HasSuffix(p, "disk") {
			<-block
		}
		return fsStat{bsize: 1, blocks: 1}, nil
	}
	h.fqdn = func(context.Context, string) string { <-block; return "x" }
	var out strings.Builder
	task.Out = &out
	t.Setenv("INPUT_GATHERTIMEOUT", "1")
	t.Setenv("INPUT_GATHERSUBSET", "!all,!min,platform,mounts")
	in, err := readInputs()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	f := gather(h, in)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %s", d)
	}
	ms := f["mounts"].([]map[string]any)
	if _, ok := ms[1]["size_total"]; ok || ms[0]["size_total"] != uint64(1) || f["fqdn"] != "web1" {
		t.Fatalf("mounts %v fqdn %v", ms, f["fqdn"])
	}
	if strings.Count(out.String(), "type=warning") != 2 {
		t.Fatalf("log %s", out.String())
	}
}

func TestDistributions(t *testing.T) {
	for _, tc := range []struct {
		osRelease, debianVersion string
		want                     [5]string // distribution, version, major, release, family
	}{
		{"ID=alpine\nVERSION_ID=3.22.1\nNAME=\"Alpine Linux\"\n", "", [5]string{"Alpine", "3.22.1", "3", "NA", "Alpine"}},
		{"ID=rocky\nID_LIKE=\"rhel centos fedora\"\nVERSION_ID=\"9.4\"\n", "", [5]string{"Rocky", "9.4", "9", "NA", "RedHat"}},
		{"ID=ubuntu\nID_LIKE=debian\nVERSION_ID=\"24.04\"\nVERSION_CODENAME=noble\n", "trixie/sid", [5]string{"Ubuntu", "24.04", "24", "noble", "Debian"}},
		{"ID=debian\nVERSION_CODENAME=forky\n", "forky/sid", [5]string{"Debian", "NA", "NA", "forky", "Debian"}},
		{"ID=mylinux\nID_LIKE=suse\nNAME=\"My Linux\"\nVERSION_ID=1\n", "", [5]string{"My Linux", "1", "1", "NA", "Suse"}},
		{"ID=weird\n", "", [5]string{"OtherLinux", "NA", "NA", "NA", "OtherLinux"}},
		{"", "", [5]string{"OtherLinux", "NA", "NA", "NA", "OtherLinux"}},
	} {
		root := t.TempDir()
		os.MkdirAll(filepath.Join(root, "etc"), 0o755)
		os.WriteFile(filepath.Join(root, "etc/os-release"), []byte(tc.osRelease), 0o644)
		if tc.debianVersion != "" {
			os.WriteFile(filepath.Join(root, "etc/debian_version"), []byte(tc.debianVersion), 0o644)
		}
		f := map[string]any{}
		distribution(host{root: root}, inputs{}, f)
		got := [5]string{f["distribution"].(string), f["distribution_version"].(string), f["distribution_major_version"].(string),
			f["distribution_release"].(string), f["os_family"].(string)}
		if got != tc.want {
			t.Errorf("%q: got %v, want %v", tc.osRelease, got, tc.want)
		}
	}
}

func TestParseINI(t *testing.T) {
	got, err := parseINI("# c\n[a]\nK = v=1\nurl: http://x\n[b]\n\n[a]\nz=2\n")
	want := map[string]any{"a": map[string]any{"k": "v=1", "url": "http://x", "z": "2"}, "b": map[string]any{}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v %v", got, err)
	}
	for _, bad := range []string{"", "k=v\n", "[a]\nnovalue\n", "   \n"} {
		if _, err := parseINI(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestRoutes(t *testing.T) {
	if gw, dev := defaultRoute4("eth0\t00000000\t00000000\t0001\t0\t0\t0\t00000000\n"); dev != "" {
		t.Errorf("a default route without gateway gave %s %s", gw, dev)
	}
	if gw, dev := defaultRoute4("eth0\tzz\n\nx\t00000000\tGG\t0003\t0\t0\t0\t00000000\n"); dev != "" {
		t.Errorf("junk gave %s %s", gw, dev)
	}
	if gw, dev := defaultRoute6("00000000000000000000000000000000 00 00000000000000000000000000000000 00 00000000000000000000000000000001 00000400 0 0 0 lo\n"); dev != "" {
		t.Errorf("a loopback route gave %s %s", gw, dev)
	}
}

func TestVirtualHost(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "proc"), 0o755)
	os.WriteFile(filepath.Join(root, "proc/modules"), []byte("kvm_intel 1 0 - Live\nkvm 2 1 kvm_intel, Live\n"), 0o644)
	f := map[string]any{}
	virtual(host{root: root}, inputs{}, f)
	if f["virtualization_type"] != "kvm" || f["virtualization_role"] != "host" {
		t.Fatalf("%v", f)
	}
	f = map[string]any{}
	virtual(host{root: t.TempDir()}, inputs{}, f)
	if f["virtualization_type"] != "NA" || f["virtualization_role"] != "NA" {
		t.Fatalf("%v", f)
	}
}

func TestUnescapeMount(t *testing.T) {
	for in, want := range map[string]string{`/a\040b`: "/a b", `/a\011`: "/a\t", `/x\`: `/x\`, `/x\04`: `/x\04`, `\134`: `\`, `/a\999`: `/a\999`} {
		if got := unescapeMount(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
