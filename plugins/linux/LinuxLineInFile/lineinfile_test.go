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
		name, before string
		inputs       map[string]string
		after        string
	}{
		{"replace the last match", "a\nPort 22\nPort 23\n", map[string]string{"LINE": "Port 2222", "REGEXP": "^#?Port "}, "a\nPort 22\nPort 2222\n"},
		{"line present already", "a\nb\n", map[string]string{"LINE": "b"}, "a\nb\n"},
		{"append at the end", "a\nb", map[string]string{"LINE": "c"}, "a\nb\nc"},
		{"no regexp match appends", "a\n", map[string]string{"LINE": "x=1", "REGEXP": "^x="}, "a\nx=1\n"},
		{"insert after the last match", "[s]\nk=1\n[t]\n", map[string]string{"LINE": "k=2", "INSERTAFTER": `^\[s\]`}, "[s]\nk=2\nk=1\n[t]\n"},
		{"insert before", "a\nb\n", map[string]string{"LINE": "x", "INSERTBEFORE": "^b"}, "a\nx\nb\n"},
		{"insert at the top", "a\n", map[string]string{"LINE": "x", "INSERTBEFORE": "BOF"}, "x\na\n"},
		{"indent kept", "a\n", map[string]string{"LINE": "    listen 80;"}, "a\n    listen 80;\n"},
		{"crlf kept", "a\r\nb\r\n", map[string]string{"LINE": "c"}, "a\r\nb\r\nc\r\n"},
		{"mixed endings: a CRLF line is removed", "a\nb\r\n", map[string]string{"STATE": "absent", "LINE": "b"}, "a\n"},
		{"mixed endings: a CRLF line is found", "a\nb\r\n", map[string]string{"LINE": "b"}, "a\nb\r\n"},
		{"absent by regexp", "a\n#x\nx=1\nx=2\n", map[string]string{"STATE": "absent", "REGEXP": "^x="}, "a\n#x\n"},
		{"absent by line", "a\nb\na\n", map[string]string{"STATE": "absent", "LINE": "a"}, "b\n"},
		{"pattern spaces kept", "ListenBackLog 5\nListen 80\nListenX\n", map[string]string{"LINE": "Listen 8080", "REGEXP": "^Listen "}, "ListenBackLog 5\nListen 8080\nListenX\n"},
		{"create", "", map[string]string{"LINE": "x", "CREATE": "true"}, "x\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "demo.conf")
			if tt.before != "" || tt.inputs["CREATE"] == "" {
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

func TestBackup(t *testing.T) {
	task.Out = io.Discard
	dir := t.TempDir()
	p := filepath.Join(dir, "demo.conf")
	os.WriteFile(p, []byte("a\n"), 0o644)
	t.Setenv("INPUT_PATH", p)
	t.Setenv("INPUT_LINE", "b")
	t.Setenv("INPUT_BACKUP", "true")
	if err := run(&task.Run{}); err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(p + ".*~")
	if len(matches) != 1 {
		t.Fatalf("backups %v", matches)
	}
	if b, _ := os.ReadFile(matches[0]); string(b) != "a\n" {
		t.Errorf("backup holds %q", b)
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
		{"path required", map[string]string{"LINE": "x"}, "path is required"},
		{"line required", map[string]string{"PATH": "f"}, "line is required"},
		{"absent needs something", map[string]string{"PATH": "f", "STATE": "absent"}, "line or regexp"},
		{"missing file", map[string]string{"PATH": "nope", "LINE": "x"}, "does not exist"},
		{"bad regexp", map[string]string{"PATH": "f", "LINE": "x", "REGEXP": "("}, "not a valid"},
		{"both positions", map[string]string{"PATH": "f", "LINE": "x", "INSERTAFTER": "a", "INSERTBEFORE": "b"}, "not both"},
		{"bad state", map[string]string{"PATH": "f", "LINE": "x", "STATE": "gone"}, "not one of"},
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
