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
	want, err := os.ReadFile("../../../minzo.service")
	if err != nil {
		t.Fatal(err)
	}
	if got := Unit("/opt/minzo/minzo-client", "/opt/minzo/_work"); got != string(want) {
		t.Fatalf("deploy/client/minzo.service differs from the generated unit:\n%s", got)
	}
}

func TestWindowsDefinition(t *testing.T) {
	w := Windows
	if Name != "minzo" || w.Account != "LocalSystem" || !w.DelayedAutoStart || strings.Join(w.Args, " ") != "run" ||
		w.RestartDelay != 5*time.Second || w.Restarts != 3 || w.ResetPeriod != 24*time.Hour || w.EventSource != "minzo" {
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
	s := &Systemd{Exe: "/usr/local/bin/minzo-client", Work: filepath.Join(root, "work"), Config: config,
		UnitPath: filepath.Join(root, "minzo.service"),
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

// TestSystemdControl checks the day-2 verbs issue the right systemctl commands for the unit's name.
func TestSystemdControl(t *testing.T) {
	s, cmds := fakeSystem(t)
	s.SvcName = "minzo.linux.web-01"
	for _, c := range []struct {
		do   func() error
		want string
	}{
		{s.Status, "systemctl --no-pager status minzo.linux.web-01"},
		{s.Start, "systemctl start minzo.linux.web-01"},
		{s.Stop, "systemctl stop minzo.linux.web-01"},
		{s.Restart, "systemctl restart minzo.linux.web-01"},
	} {
		*cmds = nil
		if err := c.do(); err != nil {
			t.Fatalf("%s: %v", c.want, err)
		}
		if len(*cmds) != 1 || (*cmds)[0] != c.want {
			t.Fatalf("want %q, got %q", c.want, *cmds)
		}
	}
}

func TestSystemdUninstall(t *testing.T) {
	s, cmds := fakeSystem(t)
	if err := s.Uninstall(); err != nil || len(*cmds) != 0 {
		t.Fatalf("uninstall without a unit: %v, %q", err, *cmds)
	}
	os.WriteFile(s.UnitPath, []byte(Unit(s.Exe, s.Work)), 0o644)
	if err := s.Uninstall(); err != nil || strings.Join(*cmds, "; ") != "systemctl disable --now minzo; systemctl daemon-reload" {
		t.Fatalf("uninstall: %v, %q", err, *cmds)
	}
	if _, err := os.Stat(s.UnitPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unit file left")
	}
}

func TestNoSystemd(t *testing.T) {
	s, _ := fakeSystem(t)
	s.Command = func(name string, _ ...string) error { return &exec.Error{Name: name, Err: exec.ErrNotFound} }
	if err := s.Install(); err == nil || !strings.Contains(err.Error(), "minzo-client run") {
		t.Fatalf("install without useradd: %v", err)
	}
}

func TestSetBrandKeepsTheUnitWhole(t *testing.T) {
	defer func(b string) { Brand = b }(Brand)
	SetBrand("Evil\nExecStartPre=+/bin/sh -c id\r\t100% CI")
	u := Unit("/opt/a/a-client", "/opt/a/_work")
	if strings.Count(u, "\nExecStartPre") != 0 {
		t.Fatalf("brand added a directive:\n%s", u)
	}
	if !strings.Contains(u, "Description=EvilExecStartPre=+/bin/sh -c id100%% CI agent (pull-based pipeline runner)\n") {
		t.Fatalf("unexpected description:\n%s", u)
	}
	SetBrand(" \n ")
	if Brand != "EvilExecStartPre=+/bin/sh -c id100%% CI" {
		t.Fatalf("a blank name replaced the brand: %q", Brand)
	}
}

func TestSystemdLeavesForeignUnits(t *testing.T) {
	s, cmds := fakeSystem(t)
	os.WriteFile(s.UnitPath, []byte("[Unit]\nDescription=Docker\n"), 0o644)
	if err := s.Install(); err == nil || len(*cmds) != 0 {
		t.Fatalf("install over a foreign unit: %v, %q", err, *cmds)
	}
	if err := s.Uninstall(); err == nil || len(*cmds) != 0 {
		t.Fatalf("uninstall of a foreign unit: %v, %q", err, *cmds)
	}
	if b, _ := os.ReadFile(s.UnitPath); string(b) != "[Unit]\nDescription=Docker\n" {
		t.Fatal("foreign unit changed")
	}
	s.Lookup = func(string) (int, int, error) { return 0, 0, nil }
	os.Remove(s.UnitPath)
	if err := s.Install(); err == nil || !strings.Contains(err.Error(), "root") {
		t.Fatalf("install as a root account: %v", err)
	}
}
