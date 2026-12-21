// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCapabilities(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake tools are shell scripts")
	}
	dir := t.TempDir()
	for _, tool := range []string{"git", "bash", "docker"} {
		if err := os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	caps := Capabilities("web-01", []string{"iis", "web"}, map[string]string{"Docker": "no", "region": "eu"})
	if caps["git"] != filepath.Join(dir, "git") || caps["bash"] != filepath.Join(dir, "bash") || caps["Agent.Name"] != "web-01" || caps["Agent.OS"] != "Linux" || caps["region"] != "eu" || caps["Agent.Tags"] != "iis,web" {
		t.Fatalf("capabilities %v", caps)
	}
	// A machine with no network reports no address; any other reports one of its own.
	if ip, ok := caps["Agent.IPAddress"]; ok {
		addrs, err := net.InterfaceAddrs()
		if err != nil {
			t.Fatal(err)
		}
		own := false
		for _, a := range addrs {
			n, isNet := a.(*net.IPNet)
			own = own || isNet && n.IP.String() == ip && !n.IP.IsLoopback()
		}
		if !own {
			t.Fatalf("Agent.IPAddress %q is not an address of this machine: %v", ip, addrs)
		}
	}
	if runtime.GOARCH == "amd64" && caps["Agent.OSArchitecture"] != "X64" {
		t.Fatalf("architecture %q", caps["Agent.OSArchitecture"])
	}
	if _, ok := caps["docker"]; ok || caps["Docker"] != "no" {
		t.Fatalf("--capability Docker=no must replace the detected docker: %v", caps)
	}
	if _, ok := caps["psql"]; ok {
		t.Fatal("psql reported without being on PATH")
	}
	if v, ok := Capabilities("web-01", nil, nil)["Agent.Tags"]; ok {
		t.Fatalf("Agent.Tags %q reported for an agent with no tags", v)
	}
}
