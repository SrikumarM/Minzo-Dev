// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// runner runs a program and returns its stdout and exit code. err is set when the program did not run
// or exited non-zero, so a query that answers through its exit code reads code first. Tests pass a fake.
type runner func(name string, args ...string) (out string, code int, err error)

// manager is one package manager: the program that finds it and the commands that change packages.
type manager struct {
	tool                              string
	refresh, install, remove, upgrade []string
}

// validName is a plain package name: no option, version, architecture, glob or shell syntax.
var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

// aptLock makes apt-get wait up to 10 minutes for the lock another apt or dpkg holds, not fail at once.
// Older apt ignores the option.
// shortcut: zypper and apk still fail at once on a held lock, add ZYPP_LOCK_TIMEOUT or apk --wait when it is seen.
var aptLock = []string{"-o", "DPkg::Lock::Timeout=600"}

// managers in the order they are looked for; dnf before yum, as yum is often a link to dnf.
var managers = []manager{
	{"apt-get", slices.Concat([]string{"apt-get"}, aptLock, []string{"update"}), slices.Concat([]string{"apt-get"}, aptLock, []string{"install", "-y"}),
		slices.Concat([]string{"apt-get"}, aptLock, []string{"remove", "-y"}), slices.Concat([]string{"apt-get"}, aptLock, []string{"install", "-y", "--only-upgrade"})},
	{"dnf", []string{"dnf", "makecache"}, []string{"dnf", "install", "-y"}, []string{"dnf", "remove", "-y"}, []string{"dnf", "upgrade", "-y"}},
	{"yum", []string{"yum", "makecache"}, []string{"yum", "install", "-y"}, []string{"yum", "remove", "-y"}, []string{"yum", "update", "-y"}},
	{"zypper", []string{"zypper", "-n", "refresh"}, []string{"zypper", "-n", "install"}, []string{"zypper", "-n", "remove"}, []string{"zypper", "-n", "update"}},
	{"apk", []string{"apk", "update"}, []string{"apk", "add"}, []string{"apk", "del"}, []string{"apk", "add", "-u"}},
}

func run(r *task.Run, sh runner, has func(string) bool) error {
	names := task.List("names")
	if len(names) == 0 {
		return errors.New("the input names is required")
	}
	// shortcut: plain names only; a version pin (curl=8.1) or an arch (libc6:i386) is never seen as installed.
	// shortcut: with apt and apk a virtual name (mail-transport-agent) is never seen as installed, so it is
	// installed again on every run; read the Provides of the installed packages when that is needed.
	for _, n := range names {
		if !validName.MatchString(n) {
			return fmt.Errorf("the package name %q is not valid", n)
		}
	}
	state, err := task.Choice("state", "present", "absent", "latest")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	updateCache, _, err := task.Bool("updateCache")
	if err != nil {
		return err
	}
	use, err := task.Choice("use", "auto", "apt", "dnf", "yum", "zypper", "apk")
	if err != nil {
		return err
	}
	auto, tool := use == "" || use == "auto", use
	if use == "apt" {
		tool = "apt-get"
	}
	i := slices.IndexFunc(managers, func(m manager) bool { return has(m.tool) && (auto || m.tool == tool) })
	switch {
	case i < 0 && !auto:
		return fmt.Errorf("the input use is %s, but %s is not on PATH", use, tool)
	case i < 0:
		return errors.New("no package manager found: LinuxPackage needs apt-get, dnf, yum, zypper or apk on PATH")
	}
	m := managers[i]
	task.Log("Package manager: %s", m.tool)

	// Refreshing the lists changes no package, so it does not count as a change.
	if updateCache {
		if r.CheckOnly {
			task.Log("Would update the package cache (checkOnly)")
		} else if _, _, err := sh(m.refresh[0], m.refresh[1:]...); err != nil {
			return err
		}
	}

	var have, missing []string
	for _, n := range names {
		ok, err := installed(sh, m.tool, n, state == "present") // latest upgrades by real name only
		if err != nil {
			return err
		}
		if ok {
			have = append(have, n)
		} else {
			missing = append(missing, n)
		}
	}
	task.Log("Installed: %s. Not installed: %s.", list(have), list(missing))

	switch state {
	case "absent":
		return change(r, sh, "remove", m.remove, have)
	case "latest":
		upgrades, err := upgradable(sh, m.tool, have)
		if err != nil {
			return err
		}
		if err := change(r, sh, "install", m.install, missing); err != nil {
			return err
		}
		return change(r, sh, "upgrade", m.upgrade, upgrades)
	}
	return change(r, sh, "install", m.install, missing)
}

// change runs cmd once for all of pkgs, or nothing when pkgs is empty.
func change(r *task.Run, sh runner, verb string, cmd, pkgs []string) error {
	if len(pkgs) == 0 {
		return nil
	}
	return r.Change(verb+" "+strings.Join(pkgs, " "), func() error {
		_, _, err := sh(cmd[0], slices.Concat(cmd[1:], pkgs)...)
		return err
	})
}

// installed asks the package database whether pkg is installed. With provides, an rpm package that
// provides pkg (webserver, provided by httpd) counts too; absent removes real names only.
func installed(sh runner, tool, pkg string, provides bool) (bool, error) {
	var out string
	var code int
	var err error
	switch tool {
	case "apt-get":
		// One status a line: a multi-arch package has one per architecture.
		out, code, err = sh("dpkg-query", "-W", `-f=${Status}\n`, pkg)
	case "apk":
		_, code, err = sh("apk", "info", "-e", pkg)
	default:
		args := []string{"-q", "--quiet", pkg}
		if provides {
			args = []string{"-q", "--quiet", "--whatprovides", pkg}
		}
		_, code, err = sh("rpm", args...)
	}
	switch code {
	case 0:
		// dpkg keeps a removed package as "deinstall ok config-files"; only "... ok installed" is installed.
		if tool != "apt-get" {
			return true, nil
		}
		for line := range strings.Lines(out) {
			if strings.HasSuffix(strings.TrimSpace(line), " installed") {
				return true, nil
			}
		}
		return false, nil
	case 1:
		return false, nil
	}
	return false, err
}

// upgradable returns the packages of pkgs, all installed, that have a newer version in the cache.
func upgradable(sh runner, tool string, pkgs []string) ([]string, error) {
	if len(pkgs) == 0 {
		return nil, nil
	}
	var out string
	var code int
	var err error
	var name func(fields []string) string
	switch tool {
	case "apt-get":
		// Inst curl [8.1.2-1] (8.1.2-2 Debian:13/stable [amd64])
		out, _, err = sh("apt-get", slices.Concat([]string{"-s", "install", "--only-upgrade"}, pkgs)...)
		name = func(f []string) string {
			if len(f) > 1 && f[0] == "Inst" {
				n, _, _ := strings.Cut(f[1], ":")
				return n
			}
			return ""
		}
	case "apk":
		// (1/1) Upgrading curl (8.5.0-r0 -> 8.6.0-r0)
		out, _, err = sh("apk", slices.Concat([]string{"add", "-s", "-u"}, pkgs)...)
		name = func(f []string) string {
			if len(f) > 2 && f[1] == "Upgrading" {
				return f[2]
			}
			return ""
		}
	case "zypper":
		// v | repo-update | curl | 8.0-1.1 | 8.6-1.1 | x86_64
		out, _, err = sh("zypper", "-n", "-q", "list-updates")
		name = func(f []string) string {
			if cols := strings.Split(strings.Join(f, " "), "|"); len(cols) >= 6 {
				return strings.TrimSpace(cols[2])
			}
			return ""
		}
	default:
		// Exit code 100 means updates exist: lines of name.arch, version, repo, which dnf may wrap,
		// so every word is tried as name.arch.
		out, code, err = sh(tool, slices.Concat([]string{"-q", "check-update"}, pkgs)...)
		if code == 0 {
			return nil, nil
		}
		if code == 100 {
			err = nil
		}
		var words []string
		for line := range strings.Lines(out) {
			words = append(words, strings.Fields(line)...)
		}
		out = strings.Join(words, "\n")
		name = func(f []string) string {
			if i := strings.LastIndexByte(f[0], '.'); i > 0 {
				return f[0][:i]
			}
			return ""
		}
	}
	if err != nil {
		return nil, err
	}
	var up []string
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if n := name(f); slices.Contains(pkgs, n) && !slices.Contains(up, n) {
			up = append(up, n)
		}
	}
	return up, nil
}

func list(s []string) string {
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, ", ")
}
