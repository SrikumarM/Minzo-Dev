// SPDX-License-Identifier: Apache-2.0

package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestSystemdInstall covers AS11 and R22 on Linux.
func TestSystemdInstall(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("changing owners needs root; the test image runs as root")
	}
	s, cmds := fakeSystem(t)
	if err := s.Install(); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("useradd --system --home-dir %s --no-create-home --shell /usr/sbin/nologin minzo", s.Work)
	if len(*cmds) != 2 || (*cmds)[0] != want || (*cmds)[1] != "systemctl daemon-reload" {
		t.Fatalf("commands %q", *cmds)
	}
	unit, _ := os.ReadFile(s.UnitPath)
	if !strings.Contains(string(unit), "ExecStart=/usr/local/bin/minzo-client run") {
		t.Fatalf("unit %s", unit)
	}
	owner := func(p string) uint32 {
		st, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		return st.Sys().(*syscall.Stat_t).Uid
	}
	for _, p := range []string{s.Work, filepath.Join(s.Config, "credentials.json")} {
		if owner(p) != 4242 {
			t.Errorf("%s not owned by minzo", p)
		}
	}
	// The service account must not be able to change the work path that a later install, run as
	// root, reads from agent.json.
	for _, p := range []string{s.Config, filepath.Join(s.Config, "agent.json")} {
		if owner(p) != 0 {
			t.Errorf("%s given to minzo", p)
		}
	}
	if st, _ := os.Stat(filepath.Join(s.Config, "credentials.json")); st.Mode().Perm() != 0o600 {
		t.Fatalf("credentials.json mode changed to %v", st.Mode().Perm())
	}

	// Again: the user exists, so only the reload runs; nothing ever changes group memberships.
	// A link in place of credentials.json is given away itself; its target keeps its owner.
	target := filepath.Join(t.TempDir(), "shadow")
	os.WriteFile(target, nil, 0o600)
	creds := filepath.Join(s.Config, "credentials.json")
	os.Remove(creds)
	if err := os.Symlink(target, creds); err != nil {
		t.Fatal(err)
	}
	*cmds = nil
	if err := s.Install(); err != nil || len(*cmds) != 1 || (*cmds)[0] != "systemctl daemon-reload" {
		t.Fatalf("second install: %v, commands %q", err, *cmds)
	}
	if owner(target) != 0 {
		t.Fatal("install followed a link and gave its target to minzo")
	}
}

// TestSystemdInstallSELinux: with SELinux on, both kinds of install label the program and its folder,
// and a chcon that fails does not stop them. The other tests check that nothing runs with it off.
func TestSystemdInstallSELinux(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("changing owners needs root; the test image runs as root")
	}
	for _, user := range []string{"", "ci"} {
		s, cmds := fakeSystem(t)
		s.User, s.SELinux = user, true
		s.Lookup = func(string) (int, int, error) { return 4242, 4242, nil }
		record := s.Command
		s.Command = func(name string, args ...string) error {
			_ = record(name, args...)
			if name == "chcon" {
				return errors.New("exit status 1")
			}
			return nil
		}
		if err := s.Install(); err != nil {
			t.Fatalf("user %q: %v", user, err)
		}
		if got := strings.Join(*cmds, "; "); got != "chcon -t bin_t /usr/local/bin /usr/local/bin/minzo-client; systemctl daemon-reload" {
			t.Errorf("user %q: commands %q", user, got)
		}
		if _, err := os.Stat(s.UnitPath); err != nil {
			t.Errorf("user %q: %v", user, err)
		}
	}
}

// TestSystemdInstallSelfContained covers the self-contained install (ADR 0066): no system account
// is created, the installing user owns the work folder and credentials, and the unit runs as that
// user with no hardening.
func TestSystemdInstallSelfContained(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("changing owners needs root; the test image runs as root")
	}
	s, cmds := fakeSystem(t)
	s.User = "ci"
	s.SvcName = "minzo.linux.web-01"
	s.Lookup = func(string) (int, int, error) { return 4242, 4242, nil }
	if err := s.Install(); err != nil {
		t.Fatal(err)
	}
	if len(*cmds) != 1 || (*cmds)[0] != "systemctl daemon-reload" {
		t.Fatalf("self-contained install must not run useradd; commands %q", *cmds)
	}
	unit, _ := os.ReadFile(s.UnitPath)
	for _, want := range []string{"User=ci\n", "ExecStart=/usr/local/bin/minzo-client run --config-dir " + s.Config + "\n"} {
		if !strings.Contains(string(unit), want) {
			t.Fatalf("unit lacks %q:\n%s", want, unit)
		}
	}
	for _, no := range []string{"Group=", "NoNewPrivileges", "ProtectSystem"} {
		if strings.Contains(string(unit), no) {
			t.Fatalf("self-contained unit still has %q:\n%s", no, unit)
		}
	}
	owner := func(p string) uint32 {
		st, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		return st.Sys().(*syscall.Stat_t).Uid
	}
	for _, p := range []string{s.Work, s.Config, filepath.Join(s.Config, "agent.json"), filepath.Join(s.Config, "credentials.json")} {
		if owner(p) != 4242 {
			t.Errorf("%s not owned by the installing user", p)
		}
	}
}
