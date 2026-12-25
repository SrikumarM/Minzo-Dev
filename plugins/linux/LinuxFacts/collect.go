// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
)

func platform(h host, in inputs, f map[string]any) {
	u, err := h.uname()
	if err != nil {
		task.Warning("Platform facts are left out: uname: " + err.Error())
		return
	}
	arch := u.machine
	if len(arch) == 4 && arch[0] == 'i' && strings.HasSuffix(arch, "86") {
		arch = "i386"
	}
	host, _, _ := strings.Cut(u.nodename, ".")
	fq, ok := withTimeout(in.timeout, func() string { return h.fqdn(context.Background(), u.nodename) })
	if !ok || fq == "" {
		if !ok {
			task.Warning(fmt.Sprintf("The name lookup for fqdn took over %s: fqdn is the node name", in.timeout))
		}
		fq = u.nodename
	}
	_, domain, _ := strings.Cut(fq, ".")
	for k, v := range map[string]any{"system": u.sysname, "kernel": u.release, "kernel_version": u.version,
		"machine": u.machine, "architecture": arch, "userspace_bits": strconv.Itoa(strconv.IntSize),
		"nodename": u.nodename, "hostname": host, "fqdn": fq, "domain": domain, "machine_id": h.read("/etc/machine-id")} {
		f[k] = v
	}
}

// osNames maps an os-release ID to the distribution name; an unknown ID gives NAME.
var osNames = map[string]string{"debian": "Debian", "ubuntu": "Ubuntu", "linuxmint": "Linux Mint", "kali": "Kali",
	"raspbian": "Debian", "pop": "Pop!_OS", "alpine": "Alpine", "rhel": "RedHat", "centos": "CentOS",
	"fedora": "Fedora", "rocky": "Rocky", "almalinux": "AlmaLinux", "ol": "OracleLinux", "amzn": "Amazon",
	"sles": "SLES", "sled": "SLED", "opensuse-leap": "openSUSE Leap", "opensuse-tumbleweed": "openSUSE Tumbleweed",
	"arch": "Archlinux", "manjaro": "Manjaro", "gentoo": "Gentoo", "void": "Void", "nixos": "NixOS",
	"flatcar": "Flatcar", "clear-linux-os": "Clear Linux OS", "photon": "VMware Photon OS"}

// families maps an os-release ID or ID_LIKE word to the OS family.
var families = map[string]string{"debian": "Debian", "ubuntu": "Debian", "rhel": "RedHat", "centos": "RedHat",
	"fedora": "RedHat", "rocky": "RedHat", "almalinux": "RedHat", "ol": "RedHat", "amzn": "RedHat",
	"suse": "Suse", "sles": "Suse", "sled": "Suse", "opensuse": "Suse", "opensuse-leap": "Suse",
	"opensuse-tumbleweed": "Suse", "arch": "Archlinux", "manjaro": "Archlinux", "alpine": "Alpine",
	"gentoo": "Gentoo", "void": "Void", "nixos": "NixOS", "flatcar": "Flatcar"}

// keyValues reads KEY=value lines, without quotes, skipping comments.
func keyValues(s string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		m[strings.TrimSpace(k)] = v
	}
	return m
}

func distribution(h host, _ inputs, f map[string]any) {
	osr := h.read("/etc/os-release")
	if osr == "" {
		osr = h.read("/usr/lib/os-release")
	}
	o := keyValues(osr)
	id := strings.ToLower(o["ID"])
	name := osNames[id]
	if name == "" {
		name = o["NAME"]
	}
	if name == "" {
		name = "OtherLinux"
	}
	family := families[id]
	for _, like := range strings.Fields(strings.ToLower(o["ID_LIKE"])) {
		if family == "" {
			family = families[like]
		}
	}
	if family == "" {
		family = name
	}
	version := o["VERSION_ID"]
	// Debian keeps its point release only in /etc/debian_version.
	if dv := h.read("/etc/debian_version"); family == "Debian" && id == "debian" && dv != "" && dv[0] >= '0' && dv[0] <= '9' {
		version = dv
	}
	if version == "" {
		version = "NA"
	}
	major, _, _ := strings.Cut(version, ".")
	release := o["VERSION_CODENAME"]
	if release == "" {
		release = "NA"
	}
	f["distribution"], f["distribution_version"], f["distribution_major_version"] = name, version, major
	f["distribution_release"], f["os_family"] = release, family
}

func dateTime(h host, _ inputs, f map[string]any) {
	t := h.now()
	u := t.UTC()
	// %W: the week of the year counted from the first Monday, as strftime does.
	weekNo := (t.YearDay() + 6 - (int(t.Weekday())+6)%7) / 7
	zone, _ := t.Zone()
	f["date_time"] = map[string]any{
		"year": t.Format("2006"), "month": t.Format("01"), "day": t.Format("02"), "hour": t.Format("15"),
		"minute": t.Format("04"), "second": t.Format("05"), "weekday": t.Weekday().String(),
		"weekday_number": strconv.Itoa(int(t.Weekday())), "weeknumber": fmt.Sprintf("%02d", weekNo),
		"date": t.Format("2006-01-02"), "time": t.Format("15:04:05"), "epoch": strconv.FormatInt(t.Unix(), 10),
		"epoch_int": strconv.FormatInt(t.Unix(), 10), "tz": zone, "tz_offset": t.Format("-0700"),
		"iso8601": u.Format("2006-01-02T15:04:05Z"), "iso8601_micro": u.Format("2006-01-02T15:04:05.000000Z"),
		"iso8601_basic": t.Format("20060102T150405.000000"), "iso8601_basic_short": t.Format("20060102T150405"),
	}
}

// env lists the task's environment, leaving out every variable that holds a secret's value:
// the agent's MZ_SECRET_* and MZ_CONNECTION_*_AUTH_* copies and any env: name holding one, also inside
// a longer value such as postgres://app:$(dbPass)@db.
func env(h host, _ inputs, f map[string]any) {
	all, secrets := map[string]string{}, []string{}
	for _, kv := range h.environ() {
		k, v, _ := strings.Cut(kv, "=")
		all[k] = v
		if v != "" && (strings.HasPrefix(k, "MZ_SECRET_") || strings.HasPrefix(k, "MZ_CONNECTION_") && strings.Contains(k, "_AUTH_")) {
			secrets = append(secrets, v)
		}
	}
	out := map[string]string{}
	for k, v := range all {
		if !slices.ContainsFunc(secrets, func(s string) bool { return strings.Contains(v, s) }) {
			out[k] = v
		}
	}
	f["env"] = out
}

func dns(h host, _ inputs, f map[string]any) {
	d := map[string]any{}
	opts := map[string]any{}
	add := func(k, v string) {
		l, _ := d[k].([]string)
		d[k] = append(l, v)
	}
	for _, line := range strings.Split(h.read("/etc/resolv.conf"), "\n") {
		w := strings.Fields(line)
		if len(w) < 2 || strings.HasPrefix(w[0], "#") || strings.HasPrefix(w[0], ";") {
			continue
		}
		switch w[0] {
		case "nameserver":
			add("nameservers", w[1])
		case "domain":
			d["domain"] = w[1]
		case "search", "sortlist":
			d[w[0]] = w[1:]
		case "options":
			for _, o := range w[1:] {
				if k, v, ok := strings.Cut(o, ":"); ok {
					opts[k] = v
				} else {
					opts[o] = true
				}
			}
			d["options"] = opts
		}
	}
	f["dns"] = d
}

func cmdline(h host, _ inputs, f map[string]any) {
	last, all := map[string]any{}, map[string]any{}
	for _, w := range strings.Fields(h.read("/proc/cmdline")) {
		k, v, ok := strings.Cut(w, "=")
		var val any = true
		if ok {
			val = v
		}
		last[k] = val
		switch old := all[k].(type) {
		case nil:
			all[k] = val
		case []any:
			all[k] = append(old, val)
		default:
			all[k] = []any{old, val}
		}
	}
	f["cmdline"], f["proc_cmdline"] = last, all
}

func selinux(h host, _ inputs, f map[string]any) {
	enforce := h.read("/sys/fs/selinux/enforce")
	if enforce == "" {
		f["selinux"] = map[string]any{"status": "disabled"}
		return
	}
	conf := keyValues(h.read("/etc/selinux/config"))
	mode := map[string]string{"1": "enforcing", "0": "permissive"}[enforce]
	f["selinux"] = map[string]any{"status": "enabled", "mode": mode, "config_mode": conf["SELINUX"],
		"type": conf["SELINUXTYPE"], "policyvers": h.read("/sys/fs/selinux/policyvers")}
}

func apparmor(h host, _ inputs, f map[string]any) {
	st := "disabled"
	if h.exists("/sys/kernel/security/apparmor") {
		st = "enabled"
	}
	f["apparmor"] = map[string]any{"status": st}
}

func fips(h host, _ inputs, f map[string]any) {
	f["fips"] = h.read("/proc/sys/crypto/fips_enabled") == "1"
}

func user(h host, _ inputs, f map[string]any) {
	uid, euid, gid, egid := h.ids()
	f["real_user_id"], f["effective_user_id"], f["real_group_id"], f["effective_group_id"] = uid, euid, gid, egid
	f["user_uid"], f["user_gid"] = euid, egid
	for _, line := range strings.Split(h.read("/etc/passwd"), "\n") {
		// name:password:uid:gid:gecos:home:shell
		p := strings.Split(line, ":")
		if len(p) == 7 && p[2] == strconv.Itoa(euid) {
			f["user_id"], f["user_gecos"], f["user_dir"], f["user_shell"] = p[0], p[4], p[5], p[6]
			if g, err := strconv.Atoi(p[3]); err == nil {
				f["user_gid"] = g
			}
			return
		}
	}
	f["user_id"] = strconv.Itoa(euid)
}

func serviceMgr(h host, _ inputs, f map[string]any) {
	comm := h.read("/proc/1/comm")
	mgr := map[string]string{"systemd": "systemd", "upstart": "upstart", "runit": "runit", "runit-init": "runit",
		"s6-svscan": "s6", "openrc-init": "openrc", "launchd": "launchd", "dinit": "dinit"}[comm]
	switch {
	case mgr != "":
	case h.exists("/run/systemd/system"):
		mgr = "systemd"
	case h.exists("/run/openrc") || comm == "init" && h.exists("/sbin/openrc"):
		mgr = "openrc"
	case comm == "init" && h.exists("/etc/init.d"):
		mgr = "sysvinit"
	default:
		mgr = "service"
	}
	f["service_mgr"] = mgr
}

// pkgManagers in the order they are looked for, with the name reported.
var pkgManagers = [][2]string{{"apt-get", "apt"}, {"dnf5", "dnf5"}, {"dnf", "dnf"}, {"yum", "yum"},
	{"zypper", "zypper"}, {"apk", "apk"}, {"pacman", "pacman"}, {"emerge", "portage"},
	{"xbps-install", "xbps"}, {"swupd", "swupd"}, {"opkg", "opkg"}}

func pkgMgr(h host, _ inputs, f map[string]any) {
	f["pkg_mgr"] = "unknown"
	for _, p := range pkgManagers {
		for _, d := range []string{"/usr/bin/", "/bin/", "/usr/sbin/", "/sbin/", "/usr/local/bin/"} {
			if h.exists(d + p[0]) {
				f["pkg_mgr"] = p[1]
				return
			}
		}
	}
}

func sshKeys(h host, _ inputs, f map[string]any) {
	for _, t := range []string{"dsa", "rsa", "ecdsa", "ed25519"} {
		if w := strings.Fields(h.read("/etc/ssh/ssh_host_" + t + "_key.pub")); len(w) >= 2 {
			f["ssh_host_key_"+t+"_public"], f["ssh_host_key_"+t+"_public_keytype"] = w[1], w[0]
		}
	}
}
