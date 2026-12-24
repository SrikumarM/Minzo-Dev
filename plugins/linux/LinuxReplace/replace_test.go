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

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, before, regexp, replace, after string
	}{
		{"replace each line", "#Port 22\nPort 23\nx\n", `^#?Port .*$`, "Port 2222", "Port 2222\nPort 2222\nx\n"},
		{"groups", "a=1\nb=2\n", `^(\w+)=1$`, "${1}=on", "a=on\nb=2\n"},
		{"no match", "a\n", `^zzz$`, "y", "a\n"},
		{"same text is no change", "x=1\n", `^x=1$`, "x=1", "x=1\n"},
		{"crlf: $ before the CR", "a=1\r\nb=1\r\n", `=1$`, "=2", "a=2\r\nb=2\r\n"},
		{"spaces kept", "a\n", `^a$`, "  a  ", "  a  \n"},
		{"pattern spaces kept", "Listen 80\nListenX 1\n", `^Listen `, "Listen=", "Listen=80\nListenX 1\n"},
		{"remove lines", "a\n#c\nb\n", `^#.*\n`, "", "a\nb\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "demo.conf")
			os.WriteFile(p, []byte(tt.before), 0o644)
			t.Setenv("INPUT_PATH", p)
			t.Setenv("INPUT_REGEXP", tt.regexp)
			t.Setenv("INPUT_REPLACE", tt.replace)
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
	tests := []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"path required", map[string]string{"REGEXP": "a"}, "path is required"},
		{"regexp required", map[string]string{"PATH": "f"}, "regexp is required"},
		{"bad regexp", map[string]string{"PATH": "f", "REGEXP": "("}, "not a valid"},
		{"missing file", map[string]string{"PATH": "nope", "REGEXP": "a"}, "does not exist"},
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
