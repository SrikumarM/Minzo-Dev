// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// The automatic demands of CMakeBuild@1, AntBuild@1, GruntRun@1 and GulpRun@1.
func TestCapabilitiesT3a(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake tools are shell scripts")
	}
	dir := t.TempDir()
	for _, tool := range []string{"cmake", "ant", "node"} {
		if err := os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	caps := Capabilities("a", nil, nil)
	for name, tool := range map[string]string{"cmake": "cmake", "ant": "ant", "node.js": "node"} {
		if caps[name] != filepath.Join(dir, tool) {
			t.Errorf("%s is %q", name, caps[name])
		}
	}
	if _, ok := caps["cmd"]; ok {
		t.Fatal("cmd reported without being on PATH")
	}
}
