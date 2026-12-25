// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// host is every read WinFacts makes; nothing in it changes anything. Tests replace it.
type host interface {
	Names() (names, error)
	Version() osVersion
	// Reg reads a REG_SZ, REG_EXPAND_SZ (not expanded) or REG_DWORD value under HKLM, a DWORD in decimal;
	// false when it or its key is missing or cannot be read.
	Reg(path, name string) (string, bool)
	Memory() (memory, error)
	// CPUs is the raw GetLogicalProcessorInformationEx(RelationAll) data.
	CPUs() ([]byte, error)
	// Firmware is the raw SMBIOS data from GetSystemFirmwareTable('RSMB').
	Firmware() ([]byte, error)
	Adapters() ([]adapter, error)
	Uptime() time.Duration
	Now() time.Time
	Environ() []string
	User() (userInfo, error)
	Join() (joinInfo, error)
}

type names struct{ DNSHost, DNSDomain, FQDN, NetBIOS string }

type osVersion struct {
	Major, Minor, Build uint32
	ProductType         byte
}

type memory struct{ TotalPhys, AvailPhys, TotalPageFile, AvailPageFile uint64 }

type adapter struct {
	Name, Description, MAC, DNSSuffix string
	Index, MTU, IfType, Metric4       uint32
	Up, DHCP                          bool
	Addrs                             []netip.Prefix
	Gateways, DNS                     []netip.Addr
}

type userInfo struct{ Name, Domain, SID, Dir string }

type joinInfo struct {
	Name   string
	Status uint32 // NETSETUP_JOIN_STATUS: 2 workgroup, 3 domain
}

type inputs struct {
	collect map[string]bool
	subset  []string
	timeout time.Duration
	filter  []string
	factDir string
}

const defaultFactDir = `C:\ProgramData\Minzo\facts.d`

// minimal is the min group, gathered unless !min (or one of them) is given.
var minimal = []string{"date_time", "distribution", "env", "local", "platform", "powershell_version", "user"}

var groups = map[string][]string{
	"min":      minimal,
	"hardware": {"bios", "memory", "processor"},
	"network":  {"interfaces", "windows_domain"},
	"virtual":  {"virtual"},
	"all":      append(slices.Clone(minimal), "bios", "memory", "processor", "interfaces", "windows_domain", "virtual"),
	// Gathered by outside tools this task does not run.
	"ohai":   nil,
	"facter": nil,
}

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
			return in, fmt.Errorf("the input gatherSubset has %q, which is not a group (%s) or a collector (%s), with or without !",
				s, strings.Join(slices.Sorted(maps.Keys(groups)), ", "), strings.Join(slices.Sorted(slices.Values(groups["all"])), ", "))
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
		if _, err := path.Match(p, ""); err != nil || check.Line("filter", p) != nil {
			return in, fmt.Errorf("the input filter has %q, which is not a name pattern with * ? and [ ]", p)
		}
	}

	if in.factDir = task.Input("factPath"); in.factDir == "" {
		in.factDir = defaultFactDir
	}
	if err := check.Path("factPath", in.factDir); err != nil {
		return in, err
	}
	in.factDir = filepath.Clean(in.factDir)
	return in, nil
}

// collectors in the order they run; each returns its facts, so one that runs past gatherTimeout can be left out.
var collectors = []struct {
	name string
	fn   func(h host, in inputs) (map[string]any, error)
}{
	{"platform", platform}, {"distribution", distribution}, {"date_time", dateTime}, {"env", env}, {"user", user},
	{"powershell_version", powershell}, {"local", local}, {"bios", bios}, {"memory", mem}, {"processor", processor},
	{"interfaces", interfaces}, {"windows_domain", domain}, {"virtual", virtual},
}

type collected struct {
	facts map[string]any
	err   error
}

func gather(h host, in inputs) map[string]any {
	f := map[string]any{"gather_subset": in.subset}
	for _, c := range collectors {
		if !in.collect[c.name] {
			continue
		}
		r, ok := withTimeout(in.timeout, func() collected { m, err := c.fn(h, in); return collected{m, err} })
		switch {
		case !ok:
			task.Warning(fmt.Sprintf("The %s facts are left out: they took longer than gatherTimeout (%s)", c.name, in.timeout))
		case r.err != nil:
			task.Warning(fmt.Sprintf("The %s facts are left out: %v", c.name, r.err))
		default:
			maps.Copy(f, r.facts)
		}
	}
	return f
}

// withTimeout runs fn and gives up after d, reporting false; fn may go on in the background, writing only its own map.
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
	return infoout.Write("WinFacts", f, outs)
}

func dateTime(h host, _ inputs) (map[string]any, error) {
	t := h.Now()
	u := t.UTC()
	// %W: the week of the year counted from the first Monday, as strftime does.
	weekNo := (t.YearDay() + 6 - (int(t.Weekday())+6)%7) / 7
	zone, _ := t.Zone()
	return map[string]any{"date_time": map[string]any{
		"year": t.Format("2006"), "month": t.Format("01"), "day": t.Format("02"), "hour": t.Format("15"),
		"minute": t.Format("04"), "second": t.Format("05"), "weekday": t.Weekday().String(),
		"weekday_number": strconv.Itoa(int(t.Weekday())), "weeknumber": fmt.Sprintf("%02d", weekNo),
		"date": t.Format("2006-01-02"), "time": t.Format("15:04:05"), "epoch": strconv.FormatInt(t.Unix(), 10),
		"epoch_int": strconv.FormatInt(t.Unix(), 10), "tz": zone, "tz_offset": t.Format("-0700"),
		"iso8601": u.Format("2006-01-02T15:04:05Z"), "iso8601_micro": u.Format("2006-01-02T15:04:05.000000Z"),
		"iso8601_basic": t.Format("20060102T150405.000000"), "iso8601_basic_short": t.Format("20060102T150405"),
	}}, nil
}

// env lists the task's environment, leaving out every variable whose value holds a secret's value: the agent's
// MZ_SECRET_* and MZ_CONNECTION_*_AUTH_* copies and any env: name mapped from one, alone or inside other text. Names have no case on
// Windows, and the =C: entries cmd keeps for each drive's folder are left out.
func env(h host, _ inputs) (map[string]any, error) {
	all, secret := map[string]string{}, map[string]bool{}
	for _, kv := range h.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		if k == "" {
			continue
		}
		all[k] = v
		if u := strings.ToUpper(k); strings.HasPrefix(u, "MZ_SECRET_") || strings.HasPrefix(u, "MZ_CONNECTION_") && strings.Contains(u, "_AUTH_") {
			secret[v] = true
		}
	}
	out := map[string]string{}
	for k, v := range all {
		// A value that holds a secret inside it, such as Server=x;Password=<secret>, is left out as well.
		hides := false
		for s := range secret {
			hides = hides || s != "" && strings.Contains(v, s)
		}
		if !hides {
			out[k] = v
		}
	}
	return map[string]any{"env": out}, nil
}

// local reads each *.json, *.fact and *.ini file of factPath into local.<name without the extension>, as
// JSON or INI. Files are only read, never run. A file that cannot be read gives an error text as its
// value and a warning; a missing folder gives no local facts.
func local(_ host, in inputs) (map[string]any, error) {
	facts := map[string]any{}
	entries, _ := os.ReadDir(in.factDir)
	for _, e := range entries {
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if e.IsDir() || ext != ".json" && ext != ".fact" && ext != ".ini" {
			continue
		}
		p := filepath.Join(in.factDir, e.Name())
		v, err := localFact(p)
		if err != nil {
			task.Warning(fmt.Sprintf("The local fact file %s: %v", p, err))
			v = "error loading fact - " + err.Error()
		}
		facts[strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))] = v
	}
	return map[string]any{"local": facts}, nil
}

func localFact(p string) (any, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	if fi.Size() > 4<<20 {
		return nil, fmt.Errorf("larger than 4 MiB")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	b = []byte(strings.TrimPrefix(string(b), "\ufeff")) // a byte order mark from Notepad or PowerShell
	var v any
	if json.Unmarshal(b, &v) == nil {
		return v, nil
	}
	return parseINI(string(b))
}

// parseINI reads [section] headers and key = value or key: value lines; keys are lower case.
func parseINI(s string) (map[string]any, error) {
	out := map[string]any{}
	var sec map[string]any
	for i, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
		case line[0] == '[' && strings.HasSuffix(line, "]"):
			name := strings.TrimSpace(line[1 : len(line)-1])
			if sec, _ = out[name].(map[string]any); sec == nil {
				sec = map[string]any{}
				out[name] = sec
			}
		case sec == nil:
			return nil, fmt.Errorf("neither JSON nor INI: line %d is outside a [section]", i+1)
		default:
			k, v, ok := strings.Cut(line, "=")
			if c := strings.IndexByte(line, ':'); c >= 0 && (!ok || c < len(k)) {
				k, v, ok = line[:c], line[c+1:], true
			}
			if !ok {
				return nil, fmt.Errorf("neither JSON nor INI: line %d has no = or :", i+1)
			}
			sec[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("neither JSON nor INI")
	}
	return out, nil
}
