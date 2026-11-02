// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// An install configured before install ids gets one in its work folder, the same on every start;
// one in agent.json wins.
func TestInstallIDOf(t *testing.T) {
	work := t.TempDir()
	id, err := InstallIDOf(Config{Work: work})
	if err != nil || !installID.MatchString(id) {
		t.Fatalf("id %q %v", id, err)
	}
	if again, err := InstallIDOf(Config{Work: work}); err != nil || again != id {
		t.Fatalf("second start %q %v, want %q", again, err, id)
	}
	if got, _ := InstallIDOf(Config{Work: work, InstallID: "0123456789abcdef0123456789abcdef"}); got != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("agent.json's id lost: %q", got)
	}
	if NewInstallID() == NewInstallID() {
		t.Fatal("two installs share an id")
	}
}

// Load makes an older relative work folder absolute, so a container job never mounts a named
// volume, and refuses an install id that is not 32 hex digits; configuring again keeps the id.
func TestLoadWorkAndInstallID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "conf")
	prepareDir(t, dir)
	c := Config{URL: "https://ci.example.internal", AgentID: 7, Name: "a", Pool: "p", Work: "rel-work", InstallID: "0123456789abcdef0123456789abcdef"}
	if err := Save(dir, c, Credentials{Secret: "cas_x"}); err != nil {
		t.Fatal(err)
	}
	got, _, err := Load(dir)
	want, _ := ResolveWork("rel-work") // relative to the agent executable
	if err != nil || got.Work != want || got.InstallID != c.InstallID {
		t.Fatalf("loaded %+v %v", got, err)
	}
	if KeptInstallID(dir) != c.InstallID || !installID.MatchString(KeptInstallID(t.TempDir())) {
		t.Fatal("configure does not keep the install id")
	}
	c.InstallID = "../../x"
	if err := Save(dir, c, Credentials{Secret: "cas_x"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(dir); err == nil {
		t.Fatal("a bad install id was taken")
	}
}

// A Linux agent with the docker CLI reports the containerJobs capability the compiler demands.
func TestContainerJobsCapability(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a fake docker needs a shell script")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	caps := Capabilities("a", nil)
	if got := caps[protocol.CapabilityContainerJobs]; (runtime.GOOS == "linux") != (got == "true") {
		t.Fatalf("containerJobs %q on %s", got, runtime.GOOS)
	}
	t.Setenv("PATH", t.TempDir())
	if _, ok := Capabilities("a", nil)[protocol.CapabilityContainerJobs]; ok {
		t.Fatal("containerJobs without docker")
	}
}
