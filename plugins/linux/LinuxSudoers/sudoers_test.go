// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake records the calls that change or check a rule file; visudoErr is what its visudo answers.
type fake struct {
	calls     []string
	visudoErr error
	seen      string // the content visudo was given
	missing   error  // what finding visudo answers
}

// testMode is 0440 where the OS keeps Unix modes; Windows reports a read-only file as 0444.
func testMode() fs.FileMode {
	if runtime.GOOS == "windows" {
		return 0o666
	}
	return 0o440
}

func (f *fake) sys(dir string) sys {
	return sys{
		dir:  dir,
		root: true,
		mode: testMode(),
		visudo: func(file string) error {
			b, _ := os.ReadFile(file)
			f.seen = string(b)
			f.calls = append(f.calls, "visudo")
			return f.visudoErr
		},
		find:  func() error { return f.missing },
		chown: func(*os.File) error { f.calls = append(f.calls, "chown"); return nil },
		owned: func(fs.FileInfo) bool { return true },
	}
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name   string
		inputs map[string]string
		rule   string
	}{
		{"user, one command", map[string]string{"USER": "deploy", "COMMANDS": "/usr/bin/systemctl restart web"},
			"deploy ALL=(root) /usr/bin/systemctl restart web"},
		{"group, tags, runAs, several commands", map[string]string{"GROUP": "ops", "RUNAS": "www-data", "NOPASSWORD": "true", "SETENV": "true",
			"COMMANDS": "/usr/bin/id\r\n\n   /bin/ls    -l   /srv  \n"},
			"%ops ALL=(www-data) NOPASSWD: SETENV: /usr/bin/id, /bin/ls -l /srv"},
		{"ALL and runAs ALL", map[string]string{"USER": "admin", "RUNAS": "ALL", "COMMANDS": "ALL"}, "admin ALL=(ALL) ALL"},
		{"colon and equals escaped", map[string]string{"USER": "deploy", "COMMANDS": "/bin/chown app:app /srv\n/usr/bin/env A=1 /bin/x : ALL=(ALL) ALL"},
			`deploy ALL=(root) /bin/chown app\:app /srv, /usr/bin/env A\=1 /bin/x \: ALL\=(ALL) ALL`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			setInputs(t, tt.inputs)
			t.Setenv("INPUT_NAME", "deploy")
			path := filepath.Join(dir, "deploy")
			want := header + tt.rule + "\n"

			f := &fake{}
			r := &task.Run{CheckOnly: true}
			if err := run(r, f.sys(dir)); err != nil || !r.Changed || len(f.calls) != 0 {
				t.Fatalf("checkOnly: err %v changed %v calls %q", err, r.Changed, f.calls)
			}
			if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("checkOnly made the file: %v", err)
			}
			r = &task.Run{}
			if err := run(r, f.sys(dir)); err != nil || !r.Changed {
				t.Fatalf("err %v changed %v", err, r.Changed)
			}
			if b, _ := os.ReadFile(path); string(b) != want || f.seen != want || strings.Join(f.calls, "|") != "chown|visudo" {
				t.Errorf("file %q, visudo saw %q, calls %q; want %q", b, f.seen, f.calls, want)
			}
			if fi, _ := os.Stat(path); fi.Mode().Perm() != testMode() {
				t.Errorf("mode %v", fi.Mode())
			}
			f = &fake{}
			r = &task.Run{}
			if err := run(r, f.sys(dir)); err != nil || r.Changed || len(f.calls) != 0 {
				t.Errorf("second run: err %v changed %v calls %q", err, r.Changed, f.calls)
			}
			if left, _ := filepath.Glob(filepath.Join(dir, ".*")); len(left) != 0 {
				t.Errorf("temporary files left: %v", left)
			}
		})
	}
}

// A file that differs in content, mode or owner is rewritten.
func TestUpdate(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "deploy", "USER": "deploy", "COMMANDS": "/usr/bin/id"})
	want := header + "deploy ALL=(root) /usr/bin/id\n"
	for _, c := range []struct {
		name, content string
		mode          fs.FileMode
		owned         bool
	}{
		{"other content", "deploy ALL=(ALL) ALL\n", testMode(), true},
		{"other owner", want, testMode(), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "deploy")
			os.WriteFile(path, []byte(c.content), 0o644)
			os.Chmod(path, c.mode)
			f := &fake{}
			s := f.sys(dir)
			s.owned = func(fs.FileInfo) bool { return c.owned }
			r := &task.Run{}
			if err := run(r, s); err != nil || !r.Changed {
				t.Fatalf("err %v changed %v", err, r.Changed)
			}
			if b, _ := os.ReadFile(path); string(b) != want {
				t.Errorf("file %q", b)
			}
		})
	}
	if runtime.GOOS != "windows" {
		dir := t.TempDir()
		path := filepath.Join(dir, "deploy")
		os.WriteFile(path, []byte(want), 0o644)
		r := &task.Run{}
		if err := run(r, (&fake{}).sys(dir)); err != nil || !r.Changed {
			t.Fatalf("mode 0644: err %v changed %v", err, r.Changed)
		}
		if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o440 {
			t.Errorf("mode %v", fi.Mode())
		}
	}
}

func TestAbsent(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "deploy", "STATE": "absent"})
	dir := t.TempDir()
	path := filepath.Join(dir, "deploy")
	os.WriteFile(path, []byte("x\n"), 0o644)
	r := &task.Run{CheckOnly: true}
	if err := run(r, (&fake{}).sys(dir)); err != nil || !r.Changed {
		t.Fatalf("checkOnly: err %v changed %v", err, r.Changed)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("checkOnly removed the file")
	}
	r = &task.Run{}
	if err := run(r, (&fake{}).sys(dir)); err != nil || !r.Changed {
		t.Fatalf("err %v changed %v", err, r.Changed)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the file is still there")
	}
	r = &task.Run{}
	if err := run(r, (&fake{}).sys(dir)); err != nil || r.Changed {
		t.Errorf("second run: err %v changed %v", err, r.Changed)
	}
	// Without sudoers.d there is nothing to remove.
	if err := run(&task.Run{}, (&fake{}).sys(filepath.Join(dir, "nope"))); err != nil {
		t.Errorf("missing folder: %v", err)
	}
}

func TestErrors(t *testing.T) {
	task.Out = io.Discard
	base := map[string]string{"NAME": "deploy", "USER": "deploy", "COMMANDS": "/usr/bin/id"}
	tests := []struct {
		name    string
		inputs  map[string]string
		prepare func(dir string, f *fake, s *sys) string // returns the dir to run in
		want    string
	}{
		{"visudo refuses", base, func(dir string, f *fake, s *sys) string {
			f.visudoErr = errors.New("visudo refused the rule: syntax error")
			return dir
		}, "visudo refused"},
		{"visudo missing", base, func(dir string, f *fake, s *sys) string {
			f.missing = errors.New("visudo is not on PATH: LinuxSudoers needs the sudo package installed")
			return dir
		}, "visudo is not on PATH"},
		{"not root", base, func(dir string, f *fake, s *sys) string { s.root = false; return dir }, "needs root"},
		{"not root, absent", map[string]string{"NAME": "old", "STATE": "absent"},
			func(dir string, f *fake, s *sys) string { s.root = false; return dir }, "needs root"},
		{"no sudoers.d", base, func(dir string, f *fake, s *sys) string { return filepath.Join(dir, "nope") }, "install sudo"},
		{"rule is a folder", map[string]string{"NAME": "sub", "USER": "deploy", "COMMANDS": "/usr/bin/id"},
			func(dir string, f *fake, s *sys) string { return dir }, "not a regular file"},
		{"rule is a folder, absent", map[string]string{"NAME": "sub", "STATE": "absent"},
			func(dir string, f *fake, s *sys) string { return dir }, "not a regular file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.inputs)
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, "old"), []byte("old\n"), 0o644)
			os.Mkdir(filepath.Join(dir, "sub"), 0o755)
			f := &fake{}
			s := f.sys(dir)
			s.dir = tt.prepare(dir, f, &s)
			r := &task.Run{}
			err := run(r, s)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err %v, want %q", err, tt.want)
			}
			// Only a refusing visudo ran inside the change; every other failure comes before r.Change.
			if r.Changed != (tt.name == "visudo refuses") || tt.name != "visudo refuses" && len(f.calls) != 0 {
				t.Errorf("changed %v, calls %q", r.Changed, f.calls)
			}
			entries, _ := os.ReadDir(dir)
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			if strings.Join(names, ",") != "old,sub" {
				t.Errorf("the folder holds %v after the error", names)
			}
		})
	}
}
