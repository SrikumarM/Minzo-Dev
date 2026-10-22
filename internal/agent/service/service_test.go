// SPDX-License-Identifier: Apache-2.0

package service

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUnitMatchesDeployFile(t *testing.T) {
	want, err := os.ReadFile("../../../deploy/ci-agent.service")
	if err != nil {
		t.Fatal(err)
	}
	if got := Unit("/usr/local/bin/ci-agent", "/var/lib/ci-agent"); got != string(want) {
		t.Fatalf("deploy/ci-agent.service differs from the generated unit:\n%s", got)
	}
}

func TestWindowsDefinition(t *testing.T) {
	w := Windows
	if Name != "ci-agent" || w.Account != "LocalSystem" || !w.DelayedAutoStart || strings.Join(w.Args, " ") != "run" ||
		w.RestartDelay != 5*time.Second || w.Restarts != 3 || w.ResetPeriod != 24*time.Hour || w.EventSource != "ci-agent" {
		t.Fatalf("definition %+v", w)
	}
}

// fakeSystem is a host for Systemd: commands are recorded, and useradd creates the user.
func fakeSystem(t *testing.T) (*Systemd, *[]string) {
	t.Helper()
	root := t.TempDir()
	config := filepath.Join(root, "etc")
	os.MkdirAll(config, 0o755)
	os.WriteFile(filepath.Join(config, "agent.json"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(config, "credentials.json"), []byte("{}"), 0o600)
	var cmds []string
	exists := false
	s := &Systemd{Exe: "/usr/local/bin/ci-agent", Work: filepath.Join(root, "work"), Config: config,
		UnitPath: filepath.Join(root, "ci-agent.service"),
		Command: func(name string, args ...string) error {
			cmds = append(cmds, strings.TrimSpace(name+" "+strings.Join(args, " ")))
			if name == "useradd" {
				exists = true
			}
			return nil
		},
		Lookup: func(string) (int, int, error) {
			if !exists {
				return 0, 0, errors.New("unknown user")
			}
			return 4242, 4242, nil
		}}
	return s, &cmds
}

func TestSystemdUninstall(t *testing.T) {
	s, cmds := fakeSystem(t)
	if err := s.Uninstall(); err != nil || len(*cmds) != 0 {
		t.Fatalf("uninstall without a unit: %v, %q", err, *cmds)
	}
	os.WriteFile(s.UnitPath, []byte(Unit(s.Exe, s.Work)), 0o644)
	if err := s.Uninstall(); err != nil || strings.Join(*cmds, "; ") != "systemctl disable --now ci-agent; systemctl daemon-reload" {
		t.Fatalf("uninstall: %v, %q", err, *cmds)
	}
	if _, err := os.Stat(s.UnitPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unit file left")
	}
}

func TestNoSystemd(t *testing.T) {
	s, _ := fakeSystem(t)
	s.Command = func(name string, _ ...string) error { return &exec.Error{Name: name, Err: exec.ErrNotFound} }
	if err := s.Install(); err == nil || !strings.Contains(err.Error(), "ci-agent run") {
		t.Fatalf("install without useradd: %v", err)
	}
}
