// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

const (
	fwd  = "/proc/sys/net/ipv4/ip_forward"
	conf = "/etc/sysctl.d/99-minzo.conf"
)

// newMachine is a test folder holding files, keyed by slash path, plus an empty /etc/sysctl.d.
func newMachine(t *testing.T, files map[string]string, root bool) machine {
	t.Helper()
	m := machine{root: t.TempDir(), isRoot: func() bool { return root }}
	if err := os.MkdirAll(m.real("/etc/sysctl.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	for p, data := range files {
		if err := os.MkdirAll(filepath.Dir(m.real(p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(m.real(p), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

// read is a file of m, or "<none>" when it does not exist.
func read(t *testing.T, m machine, p string) string {
	t.Helper()
	data, err := os.ReadFile(m.real(p))
	if errors.Is(err, fs.ErrNotExist) {
		return "<none>"
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func setInputs(t *testing.T, in map[string]string) {
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	fwdIn := map[string]string{"NAME": "net.ipv4.ip_forward", "VALUE": "1"}
	tests := []struct {
		name      string
		files     map[string]string
		in        map[string]string
		checkOnly bool
		changed   bool
		want      map[string]string
	}{
		{"set and persist", map[string]string{fwd: "0\n"}, fwdIn, false, true,
			map[string]string{fwd: "1", conf: "net.ipv4.ip_forward = 1\n"}},
		{"already set and persisted", map[string]string{fwd: "1\n", conf: "net.ipv4.ip_forward=1\n"}, fwdIn, false, false,
			map[string]string{fwd: "1\n", conf: "net.ipv4.ip_forward=1\n"}},
		{"only the running value differs", map[string]string{fwd: "0\n", conf: "net.ipv4.ip_forward = 1\n"}, fwdIn, false, true,
			map[string]string{fwd: "1", conf: "net.ipv4.ip_forward = 1\n"}},
		{"only the file differs, other lines kept", map[string]string{fwd: "1\n", conf: "# mine\nvm.swappiness = 10\nnet.ipv4.ip_forward = 0\n"}, fwdIn, false, true,
			map[string]string{fwd: "1\n", conf: "# mine\nvm.swappiness = 10\nnet.ipv4.ip_forward = 1\n"}},
		{"checkOnly changes nothing", map[string]string{fwd: "0\n"}, fwdIn, true, true,
			map[string]string{fwd: "0\n", conf: "<none>"}},
		{"apply false keeps the running value", map[string]string{fwd: "0\n"}, map[string]string{"NAME": "net.ipv4.ip_forward", "VALUE": "1", "APPLY": "false"}, false, true,
			map[string]string{fwd: "0\n", conf: "net.ipv4.ip_forward = 1\n"}},
		{"several values compared without tabs", map[string]string{"/proc/sys/net/ipv4/ip_local_port_range": "32768\t60999\n",
			conf: "net.ipv4.ip_local_port_range =  32768   60999\n"},
			map[string]string{"NAME": "net.ipv4.ip_local_port_range", "VALUE": " 32768  60999 "}, false, false,
			map[string]string{"/proc/sys/net/ipv4/ip_local_port_range": "32768\t60999\n"}},
		{"slash spelling matches a dotted line", map[string]string{fwd: "1\n", conf: "net.ipv4.ip_forward = 0\n"},
			map[string]string{"NAME": "net/ipv4/ip_forward", "VALUE": "1"}, false, true,
			map[string]string{conf: "net/ipv4/ip_forward = 1\n"}},
		{"dotted interface name", map[string]string{"/proc/sys/net/ipv4/conf/eth0.100/rp_filter": "1\n", conf: "net/ipv4/conf/eth0.100/rp_filter = 1\n"},
			map[string]string{"NAME": "net.ipv4.conf.eth0/100.rp_filter", "VALUE": "1"}, false, false, nil},
		{"later duplicates removed, ignore-errors line matched", map[string]string{fwd: "1\n", conf: "-net.ipv4.ip_forward = 0\nnet.ipv4.ip_forward = 1\n"}, fwdIn, false, true,
			map[string]string{conf: "net.ipv4.ip_forward = 1\n"}},
		{"negative value", map[string]string{"/proc/sys/kernel/perf_event_paranoid": "2\n"},
			map[string]string{"NAME": "kernel.perf_event_paranoid", "VALUE": "-1"}, false, true,
			map[string]string{"/proc/sys/kernel/perf_event_paranoid": "-1", conf: "kernel.perf_event_paranoid = -1\n"}},
		{"sysctl.conf with CRLF", map[string]string{fwd: "1\n", "/etc/sysctl.conf": "a = 1\r\n"},
			map[string]string{"NAME": "net.ipv4.ip_forward", "VALUE": "1", "SYSCTLFILE": "/etc/sysctl.conf"}, false, true,
			map[string]string{"/etc/sysctl.conf": "a = 1\r\nnet.ipv4.ip_forward = 1\r\n", conf: "<none>"}},
		{"absent removes both spellings, running value kept", map[string]string{fwd: "1\n", conf: "net.ipv4.ip_forward = 1\nx = 2\nnet/ipv4/ip_forward=1\n"},
			map[string]string{"NAME": "net.ipv4.ip_forward", "STATE": "absent"}, false, true,
			map[string]string{fwd: "1\n", conf: "x = 2\n"}},
		{"absent and no file", nil, map[string]string{"NAME": "net.ipv4.ip_forward", "STATE": "absent"}, false, false,
			map[string]string{conf: "<none>"}},
		{"absent needs no running parameter", map[string]string{conf: "gone.param = 1\n"},
			map[string]string{"NAME": "gone.param", "STATE": "absent"}, false, true, map[string]string{conf: ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.in)
			m := newMachine(t, tt.files, true)
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, m); err != nil {
				t.Fatal(err)
			}
			if r.Changed != tt.changed {
				t.Errorf("changed %v, want %v", r.Changed, tt.changed)
			}
			for p, want := range tt.want {
				if got := read(t, m, p); got != want {
					t.Errorf("%s is %q, want %q", p, got, want)
				}
			}
			if tt.checkOnly {
				return
			}
			again := &task.Run{}
			if err := run(again, m); err != nil || again.Changed {
				t.Errorf("second run: changed %v, error %v; want no change", again.Changed, err)
			}
		})
	}
}

func TestRoot(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "net.ipv4.ip_forward", "VALUE": "1"})
	m := newMachine(t, map[string]string{fwd: "0\n"}, false)
	r := &task.Run{}
	if err := run(r, m); err == nil || !strings.Contains(err.Error(), "needs root") {
		t.Fatalf("error %v, want needs root", err)
	}
	if read(t, m, fwd) != "0\n" || read(t, m, conf) != "<none>" {
		t.Error("a run without root changed the machine")
	}
	if err := run(&task.Run{CheckOnly: true}, m); err != nil {
		t.Errorf("checkOnly without root: %v", err)
	}
	m = newMachine(t, map[string]string{fwd: "1\n", conf: "net.ipv4.ip_forward = 1\n"}, false)
	if err := run(&task.Run{}, m); err != nil {
		t.Errorf("nothing to change without root: %v", err)
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name  string
		files map[string]string
		in    map[string]string
		want  string
	}{
		{"no /proc/sys", nil, map[string]string{"NAME": "net.ipv4.ip_forward", "VALUE": "1"}, "no /proc/sys"},
		{"unknown parameter", map[string]string{fwd: "0\n"}, map[string]string{"NAME": "net.ipv4.nope", "VALUE": "1"}, "does not exist"},
		{"a group", map[string]string{fwd: "0\n"}, map[string]string{"NAME": "net.ipv4", "VALUE": "1"}, "group of kernel parameters"},
		{"sysctlFile is a folder", map[string]string{fwd: "0\n", "/etc/sysctl.d/d.conf/x": ""},
			map[string]string{"NAME": "net.ipv4.ip_forward", "VALUE": "1", "SYSCTLFILE": "/etc/sysctl.d/d.conf"}, "d.conf"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.in)
			m := newMachine(t, tt.files, true)
			if err := run(&task.Run{}, m); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %v, want one holding %q", err, tt.want)
			}
		})
	}
}

func TestKeyPath(t *testing.T) {
	for in, want := range map[string]string{
		"net.ipv4.ip_forward":              "net/ipv4/ip_forward",
		"net/ipv4/ip_forward":              "net/ipv4/ip_forward",
		"net.ipv4.conf.eth0/100.rp_filter": "net/ipv4/conf/eth0.100/rp_filter",
		"net/ipv4/conf/eth0.100/rp_filter": "net/ipv4/conf/eth0.100/rp_filter",
		"kernel":                           "kernel",
	} {
		if got := keyPath(in); got != want {
			t.Errorf("keyPath(%q) = %q, want %q", in, got, want)
		}
	}
}
