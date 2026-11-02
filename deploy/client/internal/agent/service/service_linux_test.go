// SPDX-License-Identifier: Apache-2.0

package service

import (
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
	want := fmt.Sprintf("useradd --system --home-dir %s --no-create-home --shell /usr/sbin/nologin agenthall", s.Work)
	if len(*cmds) != 2 || (*cmds)[0] != want || (*cmds)[1] != "systemctl daemon-reload" {
		t.Fatalf("commands %q", *cmds)
	}
	unit, _ := os.ReadFile(s.UnitPath)
	if !strings.Contains(string(unit), "ExecStart=/usr/local/bin/agenthall-client run") {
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
			t.Errorf("%s not owned by agenthall", p)
		}
	}
	// The service account must not be able to change the work path that a later install, run as
	// root, reads from agent.json.
	for _, p := range []string{s.Config, filepath.Join(s.Config, "agent.json")} {
		if owner(p) != 0 {
			t.Errorf("%s given to agenthall", p)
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
		t.Fatal("install followed a link and gave its target to agenthall")
	}
}
