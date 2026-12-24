// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// The real Windows calls, on a copy in a temporary folder only: a rewrite keeps the hidden attribute,
// and a read-only file is refused and left as it is.
func TestRealAttributes(t *testing.T) {
	task.Out = io.Discard
	p := filepath.Join(t.TempDir(), "hosts")
	os.WriteFile(p, []byte(stock), 0o644)
	if err := (winAttrs{}).Add(p, hidden); err != nil {
		t.Fatal(err)
	}
	in := inputs(map[string]string{"hostname": "mz-test.minzo.local", "ip": "127.0.0.2", "file": p})
	if err := run(&task.Run{}, winAttrs{}, in, ""); err != nil {
		t.Fatal(err)
	}
	if a, err := (winAttrs{}).Get(p); err != nil || a&hidden == 0 {
		t.Errorf("attributes %#x, %v", a, err)
	}
	want := stock + "127.0.0.2\tmz-test.minzo.local\r\n"
	if b, _ := os.ReadFile(p); string(b) != want {
		t.Errorf("file %q", b)
	}

	if err := (winAttrs{}).Add(p, readOnly); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(p, 0o644) }) // so the temp folder can be removed
	in = inputs(map[string]string{"hostname": "mz-test.minzo.local", "state": "absent", "file": p})
	if err := run(&task.Run{}, winAttrs{}, in, ""); err == nil {
		t.Error("a read-only file was changed")
	}
	if b, _ := os.ReadFile(p); string(b) != want {
		t.Errorf("file %q", b)
	}
}
