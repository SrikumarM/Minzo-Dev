// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

const (
	b = "# BEGIN MANAGED BLOCK"
	e = "# END MANAGED BLOCK"
)

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, before string
		inputs       map[string]string
		after        string
	}{
		{"append a new block", "a\n", map[string]string{"BLOCK": "x=1\n  y=2\n"}, "a\n" + b + "\nx=1\n  y=2\n" + e + "\n"},
		{"replace in place", "a\n" + b + "\nold\n" + e + "\nz\n", map[string]string{"BLOCK": "new"}, "a\n" + b + "\nnew\n" + e + "\nz\n"},
		{"block kept", "a\n" + b + "\nx\n" + e + "\n", map[string]string{"BLOCK": "x"}, "a\n" + b + "\nx\n" + e + "\n"},
		{"two blocks become one", b + "\n1\n" + e + "\nm\n" + b + "\n2\n" + e + "\n", map[string]string{"BLOCK": "x"}, b + "\nx\n" + e + "\nm\n"},
		{"insert after", "[s]\nk\n", map[string]string{"BLOCK": "x", "INSERTAFTER": `^\[s\]`}, "[s]\n" + b + "\nx\n" + e + "\nk\n"},
		{"insert at the top", "a\n", map[string]string{"BLOCK": "x", "INSERTBEFORE": "BOF"}, b + "\nx\n" + e + "\na\n"},
		{"own marker", "a\n", map[string]string{"BLOCK": "x", "MARKER": "// {mark} app"}, "a\n// BEGIN app\nx\n// END app\n"},
		{"crlf kept", "a\r\n", map[string]string{"BLOCK": "x\r\ny"}, "a\r\n" + b + "\r\nx\r\ny\r\n" + e + "\r\n"},
		{"absent", "a\n" + b + "\nx\n" + e + "\nz\n", map[string]string{"STATE": "absent"}, "a\nz\n"},
		{"absent kept", "a\n", map[string]string{"STATE": "absent"}, "a\n"},
		{"create", "", map[string]string{"BLOCK": "x", "CREATE": "true"}, b + "\nx\n" + e + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "demo.conf")
			if tt.inputs["CREATE"] == "" {
				os.WriteFile(p, []byte(tt.before), 0o644)
			}
			t.Setenv("INPUT_PATH", p)
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			want := tt.after != tt.before

			r := &task.Run{CheckOnly: true}
			if err := run(r); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(p); string(b) != tt.before || r.Changed != want {
				t.Fatalf("checkOnly wrote %q, changed %v", b, r.Changed)
			}
			r = &task.Run{}
			if err := run(r); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(p); string(b) != tt.after || r.Changed != want {
				t.Errorf("file %q changed %v, want %q %v", b, r.Changed, tt.after, want)
			}
			r = &task.Run{}
			if err := run(r); err != nil || r.Changed {
				t.Errorf("second run changed %v, %v", r.Changed, err)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "f"), []byte("a\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "open"), []byte(b+"\nx\n"), 0o644)
	tests := []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"path required", map[string]string{}, "path is required"},
		{"marker without mark", map[string]string{"PATH": "f", "MARKER": "# managed"}, "{mark}"},
		{"missing file", map[string]string{"PATH": "nope"}, "does not exist"},
		{"no end marker", map[string]string{"PATH": "open"}, "no \"# END"},
		{"both positions", map[string]string{"PATH": "f", "INSERTAFTER": "a", "INSERTBEFORE": "b"}, "not both"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.inputs {
				if k == "PATH" {
					v = filepath.Join(dir, v)
				}
				t.Setenv("INPUT_"+k, v)
			}
			if err := run(&task.Run{}); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %v, want %q", err, tt.want)
			}
		})
	}
}
