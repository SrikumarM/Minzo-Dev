// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/linux/internal/negtest"
)

// FuzzInputs: no input panics; a failed run leaves the folder as it was; a successful one leaves a file in
// which the section is there once (or gone), no other section appeared, and a second run changes nothing.
func FuzzInputs(f *testing.F) {
	f.Add("epel", "EPEL", "https://dl.example.com/epel/", "", "pw", "10", "true", "present", "kernel*")
	f.Add("base", "Base again", "https://b.example.com", "base", "", "", "", "present", "")
	f.Add("base", "", "", "base", "", "", "", "absent", "")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "`echo INJECTED`", "../x", "a\nb", "-1", "yes", "gone", "a b")
	f.Add("e]", "E\n[evil]\nbaseurl=x", "https://a.example.com\n[evil]", "-x", "pw\r", "abc", "1", "", "x|y")
	f.Add("epel", "E", "https://u:p@a.example.com", ".x", "", "100", "false", "present", "--x")
	f.Fuzz(func(t *testing.T, name, desc, baseurl, file, password, priority, enabled, state, exclude string) {
		task.Out = io.Discard
		dir := t.TempDir()
		repos := filepath.Join(dir, "repos")
		os.Mkdir(repos, 0o755)
		basePath := filepath.Join(repos, "base.repo")
		os.WriteFile(basePath, []byte(other), 0o644)
		env := map[string]string{"NAME": name, "DESCRIPTION": desc, "BASEURL": baseurl, "FILE": file, "PASSWORD": password,
			"PRIORITY": priority, "ENABLED": enabled, "STATE": state, "EXCLUDE": exclude, "REPOSDIR": repos}
		for k, v := range env {
			if err := os.Setenv("INPUT_"+k, v); err != nil {
				t.Skip("the environment cannot hold this value") // a NUL byte: the agent cannot pass it either
			}
			defer os.Unsetenv("INPUT_" + k)
		}
		before := negtest.Snapshot(t, dir)
		r := &task.Run{}
		if err := run(r); err != nil {
			if r.Changed {
				t.Fatalf("changed after the error %v", err)
			}
			if negtest.Snapshot(t, dir) != before {
				t.Fatalf("the folder changed after the error %v", err)
			}
			return
		}
		id := strings.TrimSpace(name)
		fname := strings.TrimSpace(file)
		if fname == "" {
			fname = id
		}
		p := filepath.Join(repos, fname+".repo")
		d, err := textfile.Read(p)
		if err != nil {
			t.Fatal(err)
		}
		secs := parse(d.Lines)
		sec, err := find(secs, id)
		if err != nil {
			t.Fatal(err)
		}
		if gone := strings.EqualFold(strings.TrimSpace(state), "absent"); gone == (sec != nil) {
			t.Fatalf("state %q, section found %v:\n%s", state, sec != nil, d.Text())
		}
		for _, s := range secs {
			if s.id != id && s.id != "base" {
				t.Fatalf("an unexpected section [%s]:\n%s", s.id, d.Text())
			}
		}
		if fname != "base" {
			if b, _ := os.ReadFile(basePath); string(b) != other {
				t.Fatalf("another file changed: %q", b)
			}
		}
		r = &task.Run{}
		if err := run(r); err != nil || r.Changed {
			t.Fatalf("second run: changed %v, %v", r.Changed, err)
		}
	})
}
