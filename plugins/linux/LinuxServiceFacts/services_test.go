// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake answers commands from a table keyed by "name args"; a missing key is a failed command.
type fake struct {
	root  string
	out   map[string]string
	tools map[string]bool
	calls []string
}

func (f *fake) host() host {
	return host{root: f.root, has: func(n string) bool { return f.tools[n] }, run: func(name string, args ...string) (string, error) {
		k := strings.Join(append([]string{name}, args...), " ")
		f.calls = append(f.calls, k)
		if o, ok := f.out[k]; ok {
			return o, nil
		}
		return "", errors.New(k + ": unrecognized option")
	}}
}

// tree writes files under a new folder: a path ending in / is a folder, mode 0755 for scripts.
func tree(t *testing.T, paths ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, p := range paths {
		full := filepath.Join(root, p)
		if strings.HasSuffix(p, "/") {
			os.MkdirAll(full, 0o755)
			continue
		}
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const unitsJSON = `[{"unit":"cron.service","load":"loaded","active":"active","sub":"running","description":"Cron"},
{"unit":"nginx.service","load":"loaded","active":"failed","sub":"failed","description":"web"},
{"unit":"setup.service","load":"loaded","active":"active","sub":"exited","description":"x"},
{"unit":"old.service","load":"not-found","active":"inactive","sub":"dead","description":"old"},
{"unit":"boot.service","load":"loaded","active":"activating","sub":"start","description":"x"},
{"unit":"sock.socket","load":"loaded","active":"active","sub":"listening","description":"x"}]`

const filesJSON = `[{"unit_file":"cron.service","state":"enabled","preset":"enabled"},
{"unit_file":"nginx.service","state":"disabled","preset":"enabled"},
{"unit_file":"setup.service","state":"static","preset":null},
{"unit_file":"ssh.service","state":"masked","preset":"enabled"},
{"unit_file":"getty@.service","state":"enabled","preset":"enabled"},
{"unit_file":"boot.service","state":"enabled","preset":"enabled"}]`

var wantSystemd = map[string]service{
	"cron.service":  {"cron.service", "running", "enabled", "systemd"},
	"nginx.service": {"nginx.service", "failed", "disabled", "systemd"},
	"setup.service": {"setup.service", "stopped", "static", "systemd"},
	"old.service":   {"old.service", "stopped", "unknown", "systemd"},
	"boot.service":  {"boot.service", "activating", "enabled", "systemd"},
	"ssh.service":   {"ssh.service", "stopped", "masked", "systemd"},
}

const units = "list-units --type=service --all --no-pager --plain --no-legend"
const files = "list-unit-files --type=service --no-pager --plain --no-legend"

func TestSystemdJSON(t *testing.T) {
	task.Out = io.Discard
	f := &fake{root: tree(t, "run/systemd/system/", "etc/init.d/cron"), out: map[string]string{
		"systemctl " + units + " --json=short": unitsJSON, "systemctl " + files + " --json=short": filesJSON}}
	got, err := gather(f.host())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, wantSystemd) {
		t.Fatalf("got %v\nwant %v", got, wantSystemd)
	}
	if len(f.calls) != 2 {
		t.Fatalf("calls %q, want only the two JSON lists", f.calls)
	}
}

// An older systemctl refuses --json, so the text columns are read.
func TestSystemdText(t *testing.T) {
	task.Out = io.Discard
	f := &fake{root: tree(t, "run/systemd/system/"), out: map[string]string{
		"systemctl " + units: "cron.service loaded active running Cron daemon\nnginx.service loaded failed failed web\n" +
			"setup.service loaded active exited x\n● old.service not-found inactive dead old\n" +
			"boot.service loaded activating start x\nsock.socket loaded active listening x\n\n",
		"systemctl " + files: "cron.service enabled enabled\nnginx.service disabled enabled\nsetup.service static -\n" +
			"ssh.service masked enabled\ngetty@.service enabled enabled\nboot.service enabled enabled\n"}}
	got, err := gather(f.host())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, wantSystemd) {
		t.Fatalf("got %v\nwant %v", got, wantSystemd)
	}
}

func TestSystemdFails(t *testing.T) {
	task.Out = io.Discard
	f := &fake{root: tree(t, "run/systemd/system/"), out: map[string]string{}}
	if _, err := gather(f.host()); err == nil || !strings.Contains(err.Error(), "systemctl") {
		t.Fatalf("error %v, want the systemctl failure", err)
	}
}

func TestOpenRC(t *testing.T) {
	task.Out = io.Discard
	f := &fake{root: tree(t, "etc/runlevels/default/sshd", "etc/runlevels/boot/hwclock", "etc/init.d/sshd"),
		tools: map[string]bool{"rc-status": true, "openrc-run": true, "service": true},
		out: map[string]string{"rc-status --servicelist --nocolor": " sshd        [  started  ]\n hwclock   [  stopped  ]\n" +
			" nginx     [  crashed  ]\n agetty    [  inactive  ]\nnot a line\n"}}
	got, err := gather(f.host())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]service{
		"sshd":    {"sshd", "running", "enabled", "openrc"},
		"hwclock": {"hwclock", "stopped", "enabled", "openrc"},
		"nginx":   {"nginx", "failed", "disabled", "openrc"},
		"agetty":  {"agetty", "inactive", "disabled", "openrc"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

func TestSysV(t *testing.T) {
	task.Out = io.Discard
	root := tree(t, "etc/init.d/cron", "etc/init.d/procps", "etc/init.d/README", "etc/init.d/x.dpkg-old", "etc/init.d/gone",
		"etc/rc2.d/S01cron", "etc/rc0.d/K01procps", "etc/rcS.d/S01procps")
	os.Chmod(filepath.Join(root, "etc/init.d/gone"), 0o644) // not executable: not a service
	f := &fake{root: root, tools: map[string]bool{"service": true},
		out: map[string]string{"service --status-all": " [ + ]  cron\n [ - ]  procps\n [ ? ]  other\n"}}
	got, err := gather(f.host())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]service{"cron": {"cron", "running", "enabled", "sysv"}, "procps": {"procps", "stopped", "disabled", "sysv"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

// Without the service program every script is listed with an unknown state.
func TestSysVNoServiceTool(t *testing.T) {
	task.Out = io.Discard
	f := &fake{root: tree(t, "etc/init.d/cron")}
	got, _ := gather(f.host())
	if want := (map[string]service{"cron": {"cron", "unknown", "disabled", "sysv"}}); !reflect.DeepEqual(got, want) || len(f.calls) != 0 {
		t.Fatalf("got %v calls %q", got, f.calls)
	}
}

func TestUpstart(t *testing.T) {
	task.Out = io.Discard
	root := tree(t, "etc/init/ssh.conf", "etc/init/tty1.conf", "etc/init.d/ssh", "etc/init.d/legacy")
	os.WriteFile(filepath.Join(root, "etc/init/tty1.override"), []byte("manual\n"), 0o644)
	f := &fake{root: root, tools: map[string]bool{"initctl": true},
		out: map[string]string{"initctl version": "init (upstart 1.12.1)\n",
			"initctl list": "ssh start/running, process 1\ntty1 stop/waiting\nnet (eth0) start/running\nnet (lo) stop/waiting\nwho stop/waiting\n"}}
	got, err := gather(f.host())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]service{
		"ssh":    {"ssh", "running", "enabled", "upstart"},
		"tty1":   {"tty1", "stopped", "disabled", "upstart"},
		"net":    {"net", "running", "unknown", "upstart"},
		"who":    {"who", "stopped", "unknown", "upstart"},
		"legacy": {"legacy", "unknown", "disabled", "sysv"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

func TestNothingFound(t *testing.T) {
	var out strings.Builder
	task.Out = &out
	t.Setenv("MZ_TEMP", t.TempDir())
	f := &fake{root: t.TempDir()}
	if err := run(f.host()); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "type=warning") || !strings.Contains(s, "variable=count;isOutput=true]0") {
		t.Fatalf("output %s", s)
	}
}

// The result file holds the services keyed by name, and count matches.
func TestRunWrites(t *testing.T) {
	var out strings.Builder
	task.Out = &out
	dir := t.TempDir()
	t.Setenv("MZ_TEMP", dir)
	f := &fake{root: tree(t, "etc/init.d/cron")}
	if err := run(f.host()); err != nil {
		t.Fatal(err)
	}
	m, _ := filepath.Glob(filepath.Join(dir, "LinuxServiceFacts-*.json"))
	if len(m) != 1 {
		t.Fatalf("result files %v", m)
	}
	b, _ := os.ReadFile(m[0])
	var res struct{ Services map[string]service }
	if err := json.Unmarshal(b, &res); err != nil || res.Services["cron"].Source != "sysv" {
		t.Fatalf("result %s: %v", b, err)
	}
	if !strings.Contains(out.String(), "variable=count;isOutput=true]1") {
		t.Fatalf("output %s", out.String())
	}
}

// FuzzParse: any command output gives a result or an error, never a panic.
func FuzzParse(f *testing.F) {
	f.Add(unitsJSON, filesJSON)
	f.Add("cron.service loaded active running x\n● a b c d\n", "a b\n")
	f.Add(" sshd [ started ]\n x [", " [ + ] cron\n [ \n")
	f.Add("x (y) start/running\n(\n", "")
	f.Fuzz(func(t *testing.T, a, b string) {
		task.Out = io.Discard
		root := t.TempDir()
		out := map[string]string{}
		for _, k := range []string{"systemctl " + units, "systemctl " + units + " --json=short", "rc-status --servicelist --nocolor", "initctl list"} {
			out[k] = a
		}
		for _, k := range []string{"systemctl " + files, "systemctl " + files + " --json=short", "service --status-all"} {
			out[k] = b
		}
		out["initctl version"] = "upstart"
		fk := &fake{root: root, out: out, tools: map[string]bool{"initctl": true, "service": true}}
		gather(fk.host())
		os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0o755)
		gather(fk.host())
		fk.tools = map[string]bool{"rc-status": true, "openrc-run": true}
		os.RemoveAll(filepath.Join(root, "run"))
		gather(fk.host())
	})
}
