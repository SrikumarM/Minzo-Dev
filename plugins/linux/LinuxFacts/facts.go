// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
)

// host is the machine read: files under root ("" on the real machine) and the calls tests replace.
type host struct {
	root    string
	uname   func() (uts, error)
	statfs  func(path string) (fsStat, error)
	ifaces  func() ([]iface, error)
	now     func() time.Time
	environ func() []string
	ids     func() (uid, euid, gid, egid int)
	fqdn    func(ctx context.Context, node string) string
	exec    func(ctx context.Context, path string) ([]byte, error)
	nproc   func() int
}

type uts struct{ sysname, nodename, release, version, machine string }

type fsStat struct{ bsize, blocks, bfree, bavail, files, ffree uint64 }

type iface struct {
	name         string
	mtu          int
	mac          string
	up, loopback bool
	addrs        []netip.Prefix
}

type inputs struct {
	collect map[string]bool
	subset  []string
	timeout time.Duration
	filter  []string
	factDir string
}

// minimal is the min group, gathered unless !min (or one of them) is given.
var minimal = []string{"apparmor", "cmdline", "date_time", "distribution", "dns", "env", "fips", "local",
	"pkg_mgr", "platform", "selinux", "service_mgr", "ssh_pub_keys", "user"}

var groups = map[string][]string{
	"min":      minimal,
	"hardware": {"hardware", "mounts"},
	"network":  {"network"},
	"virtual":  {"virtual"},
	"all":      append(slices.Clone(minimal), "hardware", "mounts", "network", "virtual"),
	// Gathered by outside tools or for a language runtime this task does not use.
	"ohai":   nil,
	"facter": nil,
	"python": nil,
}

// expand is the collectors a group or collector name stands for.
func expand(name string) ([]string, bool) {
	if g, ok := groups[name]; ok {
		return g, true
	}
	return []string{name}, slices.Contains(groups["all"], name)
}

func readInputs() (inputs, error) {
	var in inputs
	in.subset = task.List("gatherSubset")
	if len(in.subset) == 0 {
		in.subset = []string{"all"}
	}
	// A name asked for wins over a negated group (!all,network), but all does not count as asking
	// (all,!hardware); a negated collector always wins.
	want, asked, drop, dropGroup := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	positive := false
	for _, s := range in.subset {
		name, neg := strings.CutPrefix(s, "!")
		name = strings.TrimSpace(name)
		names, ok := expand(name)
		if !ok {
			names := slices.Sorted(maps.Keys(groups))
			return in, fmt.Errorf("the input gatherSubset has %q, which is not a group (%s) or a collector (%s), with or without !",
				s, strings.Join(names, ", "), strings.Join(groups["all"], ", "))
		}
		if !neg {
			positive = true
			for _, n := range names {
				want[n] = true
				asked[n] = asked[n] || name != "all"
			}
			continue
		}
		_, isGroup := groups[name]
		for _, n := range names {
			switch {
			case name == "all" && slices.Contains(minimal, n): // !all leaves the min group in; only !min takes it out
			case isGroup:
				dropGroup[n] = true
			default:
				drop[n] = true
			}
		}
	}
	for n := range dropGroup {
		if !asked[n] {
			drop[n] = true
		}
	}
	if !positive {
		for _, n := range groups["all"] {
			want[n] = true
		}
	}
	for _, n := range minimal {
		want[n] = true
	}
	in.collect = map[string]bool{}
	for n := range want {
		if !drop[n] {
			in.collect[n] = true
		}
	}

	secs, err := task.Int("gatherTimeout", 10)
	if err != nil {
		return in, err
	}
	if secs < 1 || secs > 3600 {
		return in, fmt.Errorf("the input gatherTimeout is %d, not from 1 to 3600 seconds", secs)
	}
	in.timeout = time.Duration(secs) * time.Second

	in.filter = task.List("filter")
	for _, p := range in.filter {
		if _, err := path.Match(p, ""); err != nil || hasControl(p) {
			return in, fmt.Errorf("the input filter has %q, which is not a name pattern with * ? and [ ]", p)
		}
	}

	in.factDir = task.Input("factPath")
	if in.factDir == "" {
		in.factDir = "/etc/minzo/facts.d"
	}
	switch {
	case hasControl(in.factDir):
		return in, fmt.Errorf("the input factPath must be one line of printable text")
	case !strings.HasPrefix(in.factDir, "/"):
		return in, fmt.Errorf("the input factPath is %q, not an absolute path", in.factDir)
	case slices.Contains(strings.Split(in.factDir, "/"), ".."):
		return in, fmt.Errorf("the input factPath is %q: give it without .. parts", in.factDir)
	}
	in.factDir = filepath.Clean(in.factDir)
	return in, nil
}

func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// collectors in the order they run; network reads platform's hostname, virtual reads hardware's dmi.
var collectors = []struct {
	name string
	fn   func(h host, in inputs, f map[string]any)
}{
	{"platform", platform}, {"distribution", distribution}, {"date_time", dateTime}, {"env", env},
	{"dns", dns}, {"cmdline", cmdline}, {"selinux", selinux}, {"apparmor", apparmor}, {"fips", fips},
	{"user", user}, {"service_mgr", serviceMgr}, {"pkg_mgr", pkgMgr}, {"ssh_pub_keys", sshKeys},
	{"local", local}, {"hardware", hardware}, {"mounts", mounts}, {"network", network}, {"virtual", virtual},
}

func gather(h host, in inputs) map[string]any {
	f := map[string]any{"gather_subset": in.subset}
	for _, c := range collectors {
		if in.collect[c.name] {
			c.fn(h, in, f)
		}
	}
	return f
}

func run(h host) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	f := gather(h, in)
	str := func(k string) string { s, _ := f[k].(string); return s }
	def, _ := f["default_ipv4"].(map[string]any)
	addr, _ := def["address"].(string)
	outs := map[string]string{"distribution": str("distribution"), "distributionVersion": str("distribution_version"),
		"kernel": str("kernel"), "architecture": str("architecture"), "hostname": str("hostname"), "fqdn": str("fqdn"),
		"defaultIpv4": addr}
	if len(in.filter) > 0 {
		for k := range f {
			if !slices.ContainsFunc(in.filter, func(p string) bool { ok, _ := path.Match(p, k); return ok }) {
				delete(f, k)
			}
		}
	}
	task.Log("Gathered %d facts: %s", len(f), strings.Join(slices.Sorted(maps.Keys(in.collect)), ", "))
	return infoout.Write("LinuxFacts", f, outs)
}

// read is the trimmed content of a file under the root, "" when it cannot be read.
func (h host) read(p string) string {
	b, err := os.ReadFile(h.root + p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (h host) exists(p string) bool {
	_, err := os.Stat(h.root + p)
	return err == nil
}

// withTimeout runs fn and gives up after d, reporting false; fn may go on in the background.
func withTimeout[T any](d time.Duration, fn func() T) (T, bool) {
	ch := make(chan T, 1)
	go func() { ch <- fn() }()
	select {
	case v := <-ch:
		return v, true
	case <-time.After(d):
		var zero T
		return zero, false
	}
}
