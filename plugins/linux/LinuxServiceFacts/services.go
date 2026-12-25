// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
)

// host is the machine read: files under root ("" on the real machine) and programs through run.
type host struct {
	root string
	run  func(name string, args ...string) (string, error)
	has  func(name string) bool
}

type service struct {
	Name   string `json:"name"`
	State  string `json:"state"`  // running, stopped, failed, unknown, or the manager's own word for a passing state
	Status string `json:"status"` // the start setting: enabled, disabled, static, masked and so on, or unknown
	Source string `json:"source"` // systemd, openrc, upstart or sysv
}

func run(h host) error {
	svcs, err := gather(h)
	if err != nil {
		return err
	}
	task.Log("Found %d services", len(svcs))
	return infoout.Write("LinuxServiceFacts", map[string]any{"services": svcs}, map[string]string{"count": strconv.Itoa(len(svcs))})
}

// gather reads every service manager the machine runs. systemd and OpenRC each cover the
// /etc/init.d scripts themselves; Upstart machines still keep SysV scripts beside their jobs.
func gather(h host) (map[string]service, error) {
	svcs := map[string]service{}
	switch {
	case isDir(h.root + "/run/systemd/system"):
		return svcs, systemd(h, svcs)
	case h.has("rc-status") && h.has("openrc-run"):
		return svcs, openrc(h, svcs)
	}
	if h.has("initctl") {
		if v, err := h.run("initctl", "version"); err == nil && strings.Contains(v, "upstart") {
			if err := upstart(h, svcs); err != nil {
				task.Warning("Upstart jobs are left out: " + err.Error())
			}
		}
	}
	if isDir(h.root + "/etc/init.d") {
		sysv(h, svcs)
	}
	if len(svcs) == 0 {
		task.Warning("Found no service manager with services: no booted systemd, OpenRC, Upstart or /etc/init.d scripts")
	}
	return svcs, nil
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// systemd adds every service unit systemd has loaded, then the unit files it has not.
func systemd(h host, svcs map[string]service) error {
	var units []unit
	out, err := h.run("systemctl", "list-units", "--type=service", "--all", "--no-pager", "--plain", "--no-legend", "--json=short")
	if err != nil || json.Unmarshal([]byte(out), &units) != nil {
		// An older systemctl has no --json: read the columns UNIT LOAD ACTIVE SUB DESCRIPTION.
		if out, err = h.run("systemctl", "list-units", "--type=service", "--all", "--no-pager", "--plain", "--no-legend"); err != nil {
			return err
		}
		units = parseUnits(out)
	}
	var files []unitFile
	out, err = h.run("systemctl", "list-unit-files", "--type=service", "--no-pager", "--plain", "--no-legend", "--json=short")
	if err != nil || json.Unmarshal([]byte(out), &files) != nil {
		if out, err = h.run("systemctl", "list-unit-files", "--type=service", "--no-pager", "--plain", "--no-legend"); err != nil {
			return err
		}
		files = nil
		for _, f := range columns(out, 2) {
			files = append(files, unitFile{f[0], f[1]})
		}
	}
	status := map[string]string{}
	for _, f := range files {
		status[f.UnitFile] = f.State
	}
	for _, u := range units {
		if !strings.HasSuffix(u.Unit, ".service") {
			continue
		}
		st := status[u.Unit]
		if st == "" {
			st = "unknown"
		}
		svcs[u.Unit] = service{u.Unit, systemdState(u.Active, u.Sub), st, "systemd"}
	}
	for _, f := range files {
		// A template such as getty@.service is not a service until it has an instance.
		if _, ok := svcs[f.UnitFile]; !ok && strings.HasSuffix(f.UnitFile, ".service") && !strings.HasSuffix(f.UnitFile, "@.service") {
			svcs[f.UnitFile] = service{f.UnitFile, "stopped", f.State, "systemd"}
		}
	}
	return nil
}

// unit and unitFile are rows of systemctl list-units and list-unit-files; JSON keys match without case.
type unit struct{ Unit, Load, Active, Sub string }

type unitFile struct {
	UnitFile string `json:"unit_file"`
	State    string
}

func parseUnits(out string) []unit {
	var units []unit
	for _, f := range columns(out, 4) {
		units = append(units, unit{f[0], f[1], f[2], f[3]})
	}
	return units
}

// columns splits each line into fields, dropping a leading status dot, and keeps lines with at least n.
func columns(out string, n int) [][]string {
	var rows [][]string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && (f[0] == "●" || f[0] == "*" || f[0] == "×") {
			f = f[1:]
		}
		if len(f) >= n {
			rows = append(rows, f)
		}
	}
	return rows
}

func systemdState(active, sub string) string {
	switch {
	case sub == "running":
		return "running"
	case active == "failed":
		return "failed"
	case active == "inactive", sub == "dead", sub == "exited":
		return "stopped"
	case active == "":
		return "unknown"
	}
	return active // activating, deactivating, reloading
}

var (
	openrcLine  = regexp.MustCompile(`^\s*(\S+)\s+\[\s*([A-Za-z][A-Za-z ]*?)\s*\]`)
	statusAll   = regexp.MustCompile(`^\s*\[\s*([-+?])\s*\]\s+(\S+)`)
	upstartLine = regexp.MustCompile(`^(\S+)(?: \([^)]*\))? (\w+)/(\w+)`)
)

// openrc adds every service rc-status knows; one in any runlevel counts as enabled.
func openrc(h host, svcs map[string]service) error {
	out, err := h.run("rc-status", "--servicelist", "--nocolor")
	if err != nil && out == "" {
		return err
	}
	inLevel := map[string]bool{}
	levels, _ := os.ReadDir(h.root + "/etc/runlevels")
	for _, l := range levels {
		entries, _ := os.ReadDir(filepath.Join(h.root+"/etc/runlevels", l.Name()))
		for _, e := range entries {
			inLevel[e.Name()] = true
		}
	}
	for _, line := range strings.Split(out, "\n") {
		m := openrcLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		state := map[string]string{"started": "running", "stopped": "stopped", "crashed": "failed"}[m[2]]
		if state == "" {
			state = m[2]
		}
		svcs[m[1]] = service{m[1], state, enabledWord(inLevel[m[1]]), "openrc"}
	}
	return nil
}

func enabledWord(on bool) string {
	if on {
		return "enabled"
	}
	return "disabled"
}

// upstart adds every job initctl lists; a job whose files hold a manual stanza is disabled.
func upstart(h host, svcs map[string]service) error {
	out, err := h.run("initctl", "list")
	if err != nil {
		return err
	}
	for _, line := range strings.Split(out, "\n") {
		m := upstartLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		state := "stopped"
		if m[3] == "running" {
			state = "running"
		} else if old, ok := svcs[m[1]]; ok {
			state = old.State // one running instance makes the job running
		}
		status := "unknown"
		if conf, err := os.ReadFile(h.root + "/etc/init/" + m[1] + ".conf"); err == nil {
			over, _ := os.ReadFile(h.root + "/etc/init/" + m[1] + ".override")
			status = enabledWord(!hasManual(string(conf)) && !hasManual(string(over)))
		}
		svcs[m[1]] = service{m[1], state, status, "upstart"}
	}
	return nil
}

func hasManual(s string) bool {
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) == "manual" {
			return true
		}
	}
	return false
}

// notScripts are files in /etc/init.d that are not services.
var notScripts = map[string]bool{"README": true, "rc": true, "rcS": true, "skeleton": true, "functions": true, "halt": true, "reboot": true, "single": true}

// sysv adds the /etc/init.d scripts not already listed, with the state service --status-all
// reports (each script's status action), and enabled when an rc2-5 folder starts it.
func sysv(h host, svcs map[string]service) {
	state := map[string]string{}
	if h.has("service") {
		out, err := h.run("service", "--status-all")
		if err != nil && out == "" {
			task.Warning("service --status-all failed, so SysV states are unknown: " + err.Error())
		}
		for _, line := range strings.Split(out, "\n") {
			if m := statusAll.FindStringSubmatch(line); m != nil {
				state[m[2]] = map[string]string{"+": "running", "-": "stopped", "?": "unknown"}[m[1]]
			}
		}
	}
	started := map[string]bool{}
	for _, n := range "2345" {
		entries, _ := os.ReadDir(h.root + "/etc/rc" + string(n) + ".d")
		for _, e := range entries {
			if name := e.Name(); len(name) > 3 && name[0] == 'S' && isDigit(name[1]) && isDigit(name[2]) {
				started[name[3:]] = true
			}
		}
	}
	entries, _ := os.ReadDir(h.root + "/etc/init.d")
	for _, e := range entries {
		name := e.Name()
		fi, err := os.Stat(filepath.Join(h.root+"/etc/init.d", name))
		if err != nil || !fi.Mode().IsRegular() || fi.Mode()&0o111 == 0 || notScripts[name] || strings.HasPrefix(name, ".") || strings.Contains(name, ".dpkg-") {
			continue
		}
		if _, ok := svcs[name]; ok {
			continue
		}
		st := state[name]
		if st == "" {
			st = "unknown"
		}
		svcs[name] = service{name, st, enabledWord(started[name]), "sysv"}
	}
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }
