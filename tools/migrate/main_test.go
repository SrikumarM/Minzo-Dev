// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRunCountsTODOs: a conversion that leaves TODO comments lists each one and exits with 2.
func TestRunCountsTODOs(t *testing.T) {
	in, out := filepath.Join(t.TempDir(), "in.yml"), filepath.Join(t.TempDir(), "out.yml")
	if err := os.WriteFile(in, []byte("pool:\n  vmImage: ubuntu-latest\nsteps:\n  - script: echo hi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"convert", "-i", in, "-o", out}, &stdout, &stderr); code != 2 {
		t.Errorf("exit code %d, want 2; %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "1 TODO(s)") || !strings.Contains(stdout.String(), "vmImage is not supported") {
		t.Errorf("output %q", stdout.String())
	}
}
