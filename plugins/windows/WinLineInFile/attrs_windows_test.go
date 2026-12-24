// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// The real Windows calls, inside a temporary folder only: a rewrite keeps the hidden attribute.
func TestHiddenKept(t *testing.T) {
	task.Out = io.Discard
	p := filepath.Join(t.TempDir(), "app.config")
	os.WriteFile(p, []byte("a\r\n"), 0o644)
	if err := (winAttrs{}).Add(p, hidden); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INPUT_PATH", p)
	t.Setenv("INPUT_LINE", "b")
	if err := run(&task.Run{}, winAttrs{}); err != nil {
		t.Fatal(err)
	}
	if a, err := (winAttrs{}).Get(p); err != nil || a&hidden == 0 {
		t.Errorf("attributes %#x, %v", a, err)
	}
	if b, _ := os.ReadFile(p); string(b) != "a\r\nb\r\n" {
		t.Errorf("file %q", b)
	}
}
