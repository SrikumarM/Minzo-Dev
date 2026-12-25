// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake is a machine with tools on PATH, firewalld rules (as "permanent|port=8080/tcp" or
// "runtime|service=http") and ufw's added rules; calls records every change.
type fake struct {
	tools   string
	running bool
	rules   map[string]bool
	added   string
	calls   []string
}

func (f *fake) has(n string) bool { return strings.Contains(" "+f.tools+" ", " "+n+" ") }

func (f *fake) run(name string, args ...string) (string, int, error) {
	line := name + " " + strings.Join(args, " ")
	switch {
	case line == "firewall-cmd --state":
		if f.running {
			return "running\n", 0, nil
		}
		return "", 252, errors.New("not running")
	case strings.Contains(line, "--query-"):
		where := "runtime"
		if args[0] == "--permanent" {
			where = "permanent"
		}
		_, q, _ := strings.Cut(args[len(args)-1], "--query-")
		if f.rules[where+"|"+q] {
			return "yes\n", 0, nil
		}
		return "no\n", 1, errors.New("exit 1")
	case line == "ufw show added":
		return "Added user rules (see 'ufw status' for running firewall):\n" + f.added, 0, nil
	}
	f.calls = append(f.calls, line)
	return "", 0, nil
}

const services = "ssh\t\t22/tcp\t\t\t# SSH\ndomain\t\t53/tcp\ndomain\t\t53/udp\nhttp\t\t80/tcp\t\twww\n" +
	"shell\t\t514/tcp\t\tcmd\nsyslog\t\t514/udp\nntp\t\t123/udp\n"

func TestRun(t *testing.T) {
	task.Out = io.Discard
	fwd := "firewall-cmd"
	tests := []struct {
		name      string
		f         fake
		inputs    map[string]string
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"firewalld open both", fake{tools: fwd, running: true}, map[string]string{"PORT": "8080", "STATE": "open"}, false,
			"firewall-cmd --permanent --add-port=8080/tcp|firewall-cmd --add-port=8080/tcp", true},
		{"firewalld open already", fake{tools: fwd, running: true, rules: map[string]bool{"permanent|port=8080/tcp": true, "runtime|port=8080/tcp": true}},
			map[string]string{"PORT": "8080", "STATE": "open"}, false, "", false},
		{"firewalld runtime only missing", fake{tools: fwd, running: true, rules: map[string]bool{"permanent|port=8000-8100/udp": true}},
			map[string]string{"PORT": "8000-8100", "PROTOCOL": "udp", "STATE": "open"}, false, "firewall-cmd --add-port=8000-8100/udp", true},
		{"firewalld close service in a zone", fake{tools: fwd, running: true, rules: map[string]bool{"permanent|service=http": true, "runtime|service=http": true}},
			map[string]string{"SERVICE": "http", "STATE": "closed", "ZONE": "public"}, false,
			"firewall-cmd --permanent --zone=public --remove-service=http|firewall-cmd --zone=public --remove-service=http", true},
		{"firewalld closed already", fake{tools: fwd, running: true}, map[string]string{"SERVICE": "http", "STATE": "closed"}, false, "", false},
		{"checkOnly", fake{tools: fwd, running: true}, map[string]string{"PORT": "8080", "STATE": "open"}, true, "", true},
		{"auto falls back to ufw", fake{tools: fwd + " ufw"}, map[string]string{"PORT": "8080", "STATE": "open"}, false, "ufw allow 8080/tcp", true},
		{"ufw range", fake{tools: "ufw"}, map[string]string{"PORT": "8000-8100", "STATE": "open"}, false, "ufw allow 8000:8100/tcp", true},
		{"ufw open already", fake{tools: "ufw", added: "ufw allow 8080/tcp comment 'web'\n"}, map[string]string{"PORT": "8080", "STATE": "open"}, false, "", false},
		{"ufw other rule is not this one", fake{tools: "ufw", added: "ufw allow from 10.0.0.1 to any port 8080\nufw allow 8080/udp\n"},
			map[string]string{"PORT": "8080", "STATE": "open"}, false, "ufw allow 8080/tcp", true},
		{"ufw close", fake{tools: "ufw", added: "ufw allow 8080/tcp\n"}, map[string]string{"PORT": "8080", "STATE": "closed"}, false, "ufw delete allow 8080/tcp", true},
		{"ufw close a rule for both protocols", fake{tools: "ufw", added: "ufw allow 8080\nufw allow 8080/tcp\n"}, map[string]string{"PORT": "8080", "STATE": "closed"}, false,
			"ufw delete allow 8080|ufw allow 8080/udp|ufw delete allow 8080/tcp", true},
		{"ufw close tcp keeps udp of a rule for both", fake{tools: "ufw", added: "ufw allow 53\n"}, map[string]string{"PORT": "53", "PROTOCOL": "tcp", "STATE": "closed"}, false,
			"ufw delete allow 53|ufw allow 53/udp", true},
		{"ufw open by a rule for both protocols", fake{tools: "ufw", added: "ufw allow 8080\n"}, map[string]string{"PORT": "8080", "STATE": "open"}, false, "", false},
		{"ufw closed already", fake{tools: "ufw"}, map[string]string{"PORT": "8080", "STATE": "closed"}, false, "", false},
		{"ufw service as its port", fake{tools: "ufw", added: "ufw allow 80/tcp\n"}, map[string]string{"SERVICE": "www", "STATE": "open"}, false, "", false},
		{"ufw service tcp and udp", fake{tools: "ufw", added: "ufw allow 53\n"}, map[string]string{"SERVICE": "domain", "STATE": "closed"}, false, "ufw delete allow 53", true},
		{"ufw udp service sharing a tcp port", fake{tools: "ufw", added: "ufw allow 514\n"}, map[string]string{"SERVICE": "syslog", "STATE": "open"}, false, "", false},
		{"ufw app profile", fake{tools: "ufw", added: "ufw allow OpenSSH\n"}, map[string]string{"SERVICE": "OpenSSH", "STATE": "open"}, false, "", false},
		{"ufw checkOnly", fake{tools: "ufw", added: "ufw allow 123/udp\n"}, map[string]string{"SERVICE": "ntp", "STATE": "closed"}, true, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "etc"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "etc", "services"), []byte(services), 0o644); err != nil {
				t.Fatal(err)
			}
			f := tt.f
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, sys{root: root, has: f.has, run: f.run}); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, tools string
		running     bool
		inputs      map[string]string
		want        string
	}{
		{"state required", "ufw", false, map[string]string{"PORT": "80"}, "state is required"},
		{"bad state", "ufw", false, map[string]string{"PORT": "80", "STATE": "allow"}, "not one of"},
		{"port or service", "ufw", false, map[string]string{"STATE": "open"}, "either"},
		{"not both", "ufw", false, map[string]string{"STATE": "open", "PORT": "80", "SERVICE": "http"}, "either"},
		{"port too big", "ufw", false, map[string]string{"STATE": "open", "PORT": "70000"}, "not a port"},
		{"range backwards", "ufw", false, map[string]string{"STATE": "open", "PORT": "9000-8000"}, "not a port"},
		{"port not a number", "ufw", false, map[string]string{"STATE": "open", "PORT": "http"}, "not a port"},
		{"service option", "ufw", false, map[string]string{"STATE": "open", "SERVICE": "--reload"}, "not valid"},
		{"bad protocol", "ufw", false, map[string]string{"STATE": "open", "PORT": "80", "PROTOCOL": "icmp"}, "not one of"},
		{"no firewall", "", false, map[string]string{"STATE": "open", "PORT": "80"}, "no firewall found"},
		{"firewalld stopped, no ufw", "firewall-cmd", false, map[string]string{"STATE": "open", "PORT": "80"}, "not running"},
		{"ufw chosen but missing", "firewall-cmd", true, map[string]string{"STATE": "open", "PORT": "80", "BACKEND": "ufw"}, "ufw is not on PATH"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{tools: tt.tools, running: tt.running}
			err := run(&task.Run{}, sys{root: t.TempDir(), has: f.has, run: f.run})
			if err == nil || !strings.Contains(err.Error(), tt.want) || len(f.calls) != 0 {
				t.Errorf("err %v, calls %q; want an error with %q and no calls", err, f.calls, tt.want)
			}
		})
	}
}

func TestQueryError(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_STATE", "open")
	t.Setenv("INPUT_PORT", "80")
	t.Setenv("INPUT_ZONE", "nope")
	boom := errors.New("INVALID_ZONE: nope")
	sh := func(n string, a ...string) (string, int, error) {
		if a[0] == "--state" {
			return "running", 0, nil
		}
		return "", 112, boom
	}
	err := run(&task.Run{}, sys{has: func(n string) bool { return n == "firewall-cmd" }, run: sh})
	if !errors.Is(err, boom) {
		t.Errorf("err %v", err)
	}
}
