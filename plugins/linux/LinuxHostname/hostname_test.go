// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake is a machine under a temporary root. Its tools record each call and set the kernel's name;
// hostnamectl also writes /etc/hostname, as the real one does.
type fake struct {
	dir     string
	kernel  string
	tools   map[string]bool
	notRoot bool
	fail    error
	calls   []string
}

// newFake makes a root with /etc/hostname and /etc/hosts holding the given text; "-" leaves the file out.
func newFake(t *testing.T, dir, hostname, hosts, kernel string, tools ...string) *fake {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"hostname": hostname, "hosts": hosts} {
		if text != "-" {
			if err := os.WriteFile(filepath.Join(dir, "etc", name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	f := &fake{dir: dir, kernel: kernel, tools: map[string]bool{}}
	for _, tool := range tools {
		if tool == "systemd" {
			if err := os.MkdirAll(filepath.Join(dir, "run", "systemd", "system"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		f.tools[tool] = true
	}
	return f
}

func (f *fake) sys() system {
	return system{
		root:   f.dir,
		kernel: func() (string, error) { return f.kernel, nil },
		lookPath: func(n string) (string, error) {
			if f.tools[n] {
				return "/usr/bin/" + n, nil
			}
			return "", exec.ErrNotFound
		},
		run:    f.run,
		isRoot: func() bool { return !f.notRoot },
	}
}

func (f *fake) run(name string, args ...string) error {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	if f.fail != nil {
		return f.fail
	}
	f.kernel = args[len(args)-1]
	if name == "hostnamectl" {
		return os.WriteFile(filepath.Join(f.dir, "etc", "hostname"), []byte(f.kernel+"\n"), 0o644)
	}
	return nil
}

func (f *fake) read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, "etc", name))
	if errors.Is(err, os.ErrNotExist) {
		return "-"
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name                    string
		hostname, hosts, kernel string
		tools                   []string
		updateHosts, checkOnly  bool
		calls                   string
		wantHostname, wantHosts string
		changed                 bool
	}{
		{"already set", "web2\n", "", "web2", []string{"hostname"}, false, false, "", "web2\n", "", false},
		{"comments in /etc/hostname are skipped", "# set by hand\n\nweb2\n", "", "web2", nil, false, false, "", "# set by hand\n\nweb2\n", "", false},
		{"both differ, no systemd", "web1\n", "", "web1", []string{"hostname"}, false, false, "hostname -- web2", "web2\n", "", true},
		{"only the file differs", "web1\n", "", "web2", nil, false, false, "", "web2\n", "", true},
		{"only the kernel differs", "web2\n", "", "web1", []string{"hostname"}, false, false, "hostname -- web2", "web2\n", "", true},
		{"missing /etc/hostname is written", "-", "", "web2", nil, false, false, "", "web2\n", "", true},
		{"hostnamectl with systemd", "web1\n", "", "web1", []string{"hostnamectl", "hostname", "systemd"}, false, false, "hostnamectl set-hostname -- web2", "web2\n", "", true},
		{"hostnamectl without systemd running", "web1\n", "", "web1", []string{"hostnamectl", "hostname"}, false, false, "hostname -- web2", "web2\n", "", true},
		{"systemd without hostnamectl", "web1\n", "", "web1", []string{"hostname", "systemd"}, false, false, "hostname -- web2", "web2\n", "", true},
		{"checkOnly changes nothing", "web1\n", "127.0.1.1 web1\n", "web1", []string{"hostname"}, true, true, "", "web1\n", "127.0.1.1 web1\n", true},
		{"checkOnly in the right state", "web2\n", "", "web2", []string{"hostname"}, false, true, "", "web2\n", "", false},
		{"hosts: old name replaced", "web1\n", "127.0.0.1 localhost\n127.0.1.1 web1.example.com web1\n::1 localhost\n", "web1", []string{"hostname"}, true, false,
			"hostname -- web2", "web2\n", "127.0.0.1 localhost\n127.0.1.1 web2\n::1 localhost\n", true},
		{"hosts: line added", "web2\n", "127.0.0.1\tlocalhost\n", "web2", nil, true, false, "", "web2\n", "127.0.0.1\tlocalhost\n127.0.1.1 web2\n", true},
		{"hosts: a line with the name and aliases is kept", "web2\n", "127.0.1.1\tweb2.example.com web2 # mine\n", "web2", nil, true, false,
			"", "web2\n", "127.0.1.1\tweb2.example.com web2 # mine\n", false},
		{"hosts: commented name does not count", "web2\n", "127.0.1.1 old # web2\n", "web2", nil, true, false, "", "web2\n", "127.0.1.1 web2\n", true},
		{"hosts: CRLF kept", "web2\n", "127.0.0.1 localhost\r\n127.0.1.1 old\r\n", "web2", nil, true, false, "", "web2\n", "127.0.0.1 localhost\r\n127.0.1.1 web2\r\n", true},
		{"hosts: missing file created", "web2\n", "-", "web2", nil, true, false, "", "web2\n", "127.0.1.1 web2\n", true},
		{"hosts left alone without updateHosts", "web1\n", "127.0.1.1 web1\n", "web2", nil, false, false, "", "web2\n", "127.0.1.1 web1\n", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "web2")
			if tt.updateHosts {
				t.Setenv("INPUT_UPDATEHOSTS", "true")
			}
			f := newFake(t, t.TempDir(), tt.hostname, tt.hosts, tt.kernel, tt.tools...)
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.sys()); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
			if got := f.read(t, "hostname"); got != tt.wantHostname {
				t.Errorf("/etc/hostname %q, want %q", got, tt.wantHostname)
			}
			if got := f.read(t, "hosts"); got != tt.wantHosts && tt.hosts != "" {
				t.Errorf("/etc/hosts %q, want %q", got, tt.wantHosts)
			}
			if tt.checkOnly {
				return
			}
			// A second identical run finds nothing to change.
			f.calls = nil
			r = &task.Run{}
			if err := run(r, f.sys()); err != nil || r.Changed || len(f.calls) != 0 {
				t.Errorf("second run: err %v changed %v calls %q", err, r.Changed, f.calls)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	eperm := errors.New("hostname -- web2: exit status 1: hostname: sethostname: Operation not permitted")
	tests := []struct {
		name    string
		kernel  string
		tools   []string
		notRoot bool
		fail    error
		want    string
		calls   int
	}{
		{"hostname tool missing", "web1", nil, false, nil, "hostname is not on PATH", 0},
		{"not root", "web1", []string{"hostname"}, true, nil, "needs root", 0},
		{"not root, only the file", "web2", nil, true, nil, "needs root", 0},
		{"container without SYS_ADMIN", "web1", []string{"hostname"}, false, eperm, "SYS_ADMIN", 1},
		{"hostnamectl fails", "web1", []string{"hostnamectl", "systemd"}, false, errors.New("Access denied"), "Access denied", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "web2")
			t.Setenv("INPUT_UPDATEHOSTS", "true")
			f := newFake(t, t.TempDir(), "web1\n", "127.0.1.1 web1\n", tt.kernel, tt.tools...)
			f.notRoot, f.fail = tt.notRoot, tt.fail
			err := run(&task.Run{}, f.sys())
			if err == nil || !strings.Contains(err.Error(), tt.want) || len(f.calls) != tt.calls {
				t.Errorf("err %v calls %q; want an error with %q and %d calls", err, f.calls, tt.want, tt.calls)
			}
			// The kernel goes first, so a refused kernel change leaves the files as they were.
			if f.read(t, "hostname") != "web1\n" || f.read(t, "hosts") != "127.0.1.1 web1\n" {
				t.Errorf("files changed: %q %q", f.read(t, "hostname"), f.read(t, "hosts"))
			}
		})
	}
}

func TestNotRootCheckOnly(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "web2")
	f := newFake(t, t.TempDir(), "web1\n", "", "web1")
	f.notRoot = true
	f.tools["hostname"] = true
	r := &task.Run{CheckOnly: true}
	if err := run(r, f.sys()); err != nil || !r.Changed || len(f.calls) != 0 {
		t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
	}
}

func TestKernelReadError(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "web2")
	f := newFake(t, t.TempDir(), "web1\n", "", "web1", "hostname")
	s := f.sys()
	s.kernel = func() (string, error) { return "", errors.New("boom") }
	if err := run(&task.Run{}, s); err == nil || !strings.Contains(err.Error(), "kernel host name") || len(f.calls) != 0 {
		t.Errorf("err %v calls %q", err, f.calls)
	}
}

func TestValidName(t *testing.T) {
	for _, n := range []string{"a", "web-01", "Web01", "1host", "web01.example.com", strings.Repeat("a", 63), strings.Repeat("a.", 31) + "ab"} {
		if !validName(n) {
			t.Errorf("%q should be valid", n)
		}
	}
}

func TestUse(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		use, file, old, want, calls string // file is under etc/; old "-" means missing
		tools                       []string
	}{
		{"systemd", "hostname", "web1\n", "web2\n", "hostnamectl set-hostname -- web2", []string{"hostnamectl", "hostname"}},
		{"debian", "hostname", "web1\n", "web2\n", "hostname -- web2", []string{"hostnamectl", "hostname", "systemd"}},
		{"alpine", "hostname", "-", "web2\n", "hostname -- web2", []string{"hostname"}},
		{"openrc", "conf.d/hostname", "# the name\nhostname=\"web1\"\n", "# the name\nhostname=\"web2\"\n", "hostname -- web2", []string{"hostname"}},
		{"openrc", "conf.d/hostname", "-", "hostname=\"web2\"\n", "hostname -- web2", []string{"hostname"}},
		{"redhat", "sysconfig/network", "NETWORKING=yes\r\nHOSTNAME=web1\r\n", "NETWORKING=yes\r\nHOSTNAME=web2\r\n", "hostname -- web2", []string{"hostname"}},
		{"redhat", "sysconfig/network", "NETWORKING=yes\n", "NETWORKING=yes\nHOSTNAME=web2\n", "hostname -- web2", []string{"hostname"}},
		{"sles", "HOSTNAME", "web1\n", "web2\n", "hostname -- web2", []string{"hostname"}},
		{"generic", "hostname", "web1\n", "web1\n", "hostname -- web2", []string{"hostname"}},
	}
	for _, tt := range tests {
		t.Run(tt.use+" "+tt.file, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "web2")
			t.Setenv("INPUT_USE", tt.use)
			f := newFake(t, t.TempDir(), "web1\n", "", "web1", tt.tools...)
			path := filepath.Join(f.dir, "etc", tt.file)
			if tt.old != "-" {
				os.MkdirAll(filepath.Dir(path), 0o755)
				if err := os.WriteFile(path, []byte(tt.old), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			r := &task.Run{CheckOnly: true}
			if err := run(r, f.sys()); err != nil || !r.Changed || len(f.calls) != 0 {
				t.Fatalf("checkOnly: err %v changed %v calls %q", err, r.Changed, f.calls)
			}
			r = &task.Run{}
			if err := run(r, f.sys()); err != nil || !r.Changed {
				t.Fatalf("err %v changed %v", err, r.Changed)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls {
				t.Errorf("calls %q, want %q", got, tt.calls)
			}
			if data, _ := os.ReadFile(path); string(data) != tt.want {
				t.Errorf("%s %q, want %q", tt.file, data, tt.want)
			}
			f.calls = nil
			r = &task.Run{}
			if err := run(r, f.sys()); err != nil || r.Changed || len(f.calls) != 0 {
				t.Errorf("second run: err %v changed %v calls %q", err, r.Changed, f.calls)
			}
		})
	}
}

func TestUseSystemdWithoutHostnamectl(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "web2")
	t.Setenv("INPUT_USE", "systemd")
	f := newFake(t, t.TempDir(), "web1\n", "", "web1", "hostname", "systemd")
	if err := run(&task.Run{}, f.sys()); err == nil || !strings.Contains(err.Error(), "hostnamectl") || len(f.calls) != 0 {
		t.Errorf("err %v calls %q", err, f.calls)
	}
}
