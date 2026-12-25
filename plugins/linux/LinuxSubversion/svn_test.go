// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

const repo = "https://svn.example/repo/trunk"

// fake answers svn info and status from its fields and records every change it runs.
type fake struct {
	info   map[string]string // "<item> <path>" to its value
	status string
	calls  []string
}

// newFake is a working copy at dest of repo at revision 7, whose last change is 5, as is the repo's.
func newFake(dest string) *fake {
	return &fake{info: map[string]string{
		"revision " + dest: "7", "url " + dest: repo, "last-changed-revision " + dest: "5",
		"revision " + repo + "@HEAD": "9", "last-changed-revision " + repo + "@HEAD": "5",
	}}
}

func (f *fake) read(args ...string) (string, error) {
	switch args[0] {
	case "info":
		if v, ok := f.info[args[2]+" "+args[4]]; ok {
			return v + "\n", nil
		}
		return "", errors.New("E170000: no such path")
	case "status":
		return f.status, nil
	}
	return "", nil
}

func (f *fake) change(r *task.Run, args ...string) error {
	return r.Change("run svn "+strings.Join(args, " "), func() error {
		f.calls = append(f.calls, strings.Join(args, " "))
		return nil
	})
}

func try(t *testing.T, f *fake, checkOnly bool, in map[string]string) (*task.Run, string, error) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
	var out bytes.Buffer
	task.Out = &out
	t.Cleanup(func() { task.Out = io.Discard })
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r, func(inputs) (runner, error) { return f, nil })
	return r, out.String(), err
}

// wc makes dest look like a working copy.
func wc(t *testing.T) string {
	dest := filepath.Join(t.TempDir(), "wc")
	if err := os.MkdirAll(filepath.Join(dest, ".svn"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dest
}

func TestRun(t *testing.T) {
	tests := []struct {
		name    string
		dest    string // missing, wc, other, empty
		in      map[string]string
		prep    func(f *fake, dest string)
		calls   string
		after   string
		wantErr string
	}{
		{"check out", "missing", nil, nil, "checkout --quiet -- " + repo + "@HEAD {dest}", "7", ""},
		{"check out into an empty folder", "empty", nil, nil, "checkout --quiet -- " + repo + "@HEAD {dest}", "7", ""},
		{"check out a revision", "missing", map[string]string{"REVISION": "3"}, func(f *fake, d string) { f.info["revision "+repo+"@3"] = "9" }, "checkout --quiet -- " + repo + "@3 {dest}", "7", ""},
		{"checkout false", "missing", map[string]string{"CHECKOUT": "false"}, nil, "", "9", ""},
		{"up to date", "wc", nil, nil, "", "7", ""},
		{"new commit", "wc", nil, func(f *fake, d string) { f.info["last-changed-revision "+repo+"@HEAD"] = "8" },
			"update --quiet --revision HEAD -- {dest}", "7", ""},
		{"older revision", "wc", map[string]string{"REVISION": "2"}, func(f *fake, d string) {
			f.info["last-changed-revision "+repo+"@2"] = "2"
			f.info["revision "+repo+"@2"] = "9"
		},
			"update --quiet --revision 2 -- {dest}", "7", ""},
		{"no update", "wc", map[string]string{"UPDATE": "false"}, func(f *fake, d string) { f.info["last-changed-revision "+repo+"@HEAD"] = "8" }, "", "7", ""},
		{"local changes", "wc", nil, func(f *fake, d string) { f.status = "M       " + d + "/a.txt\n" }, "", "", "local changes"},
		{"local changes forced", "wc", map[string]string{"FORCE": "true"}, func(f *fake, d string) { f.status = "M       " + d + "/a.txt\n" },
			"revert --quiet --recursive -- {dest}", "7", ""},
		{"externals are no change", "wc", nil, func(f *fake, d string) {
			f.status = "X       " + d + "/ext\n\nPerforming status on external item at '" + d + "/ext':\n"
		}, "", "7", ""},
		{"switch", "wc", nil, func(f *fake, d string) { f.info["url "+d] = "https://svn.example/repo/branches/b" },
			"switch --quiet -- " + repo + "@HEAD {dest}", "7", ""},
		{"switch false keeps the url", "wc", map[string]string{"SWITCH": "false"}, func(f *fake, d string) {
			f.info["url "+d] = "https://svn.example/repo/branches/b"
			f.info["last-changed-revision https://svn.example/repo/branches/b@HEAD"] = "6"
			f.info["revision https://svn.example/repo/branches/b@HEAD"] = "9"
		}, "update --quiet --revision HEAD -- {dest}", "7", ""},
		{"other files", "other", nil, nil, "", "", "not a working copy"},
		{"in place", "other", map[string]string{"INPLACE": "true"}, nil, "checkout --quiet --force -- " + repo + "@HEAD {dest}", "7", ""},
		{"export", "missing", map[string]string{"EXPORT": "true"}, nil, "export --quiet -- " + repo + "@HEAD {dest}", "9", ""},
		{"export into an empty folder", "empty", map[string]string{"EXPORT": "true"}, nil, "export --quiet --force -- " + repo + "@HEAD {dest}", "9", ""},
		{"export exists", "other", map[string]string{"EXPORT": "true"}, nil, "", "", ""},
		{"export forced", "other", map[string]string{"EXPORT": "true", "FORCE": "true"}, nil, "export --quiet --force -- " + repo + "@HEAD {dest}", "9", ""},
		{"only the revision", "none", map[string]string{"CHECKOUT": "false", "UPDATE": "false"}, nil, "", "9", ""},
		{"repo gone", "wc", nil, func(f *fake, d string) { delete(f.info, "last-changed-revision "+repo+"@HEAD") }, "", "", "no such path"},
	}
	for _, tt := range tests {
		for _, checkOnly := range []bool{false, true} {
			t.Run(tt.name+map[bool]string{true: "/checkOnly"}[checkOnly], func(t *testing.T) {
				dest := filepath.Join(t.TempDir(), "wc")
				switch tt.dest {
				case "wc":
					dest = wc(t)
				case "empty":
					os.MkdirAll(dest, 0o755)
				case "other":
					os.MkdirAll(dest, 0o755)
					os.WriteFile(filepath.Join(dest, "x"), nil, 0o644)
				}
				f := newFake(dest)
				if tt.prep != nil {
					tt.prep(f, dest)
				}
				in := map[string]string{"REPO": repo, "DEST": dest}
				if tt.dest == "none" {
					in["DEST"] = ""
				}
				for k, v := range tt.in {
					in[k] = v
				}
				r, log, err := try(t, f, checkOnly, in)
				if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
					t.Fatalf("error %v, want %q", err, tt.wantErr)
				}
				wantCalls := strings.ReplaceAll(tt.calls, "{dest}", dest)
				if checkOnly {
					wantCalls = ""
				}
				if got := strings.Join(f.calls, "|"); got != wantCalls {
					t.Errorf("calls %q\nwant  %q", got, wantCalls)
				}
				if r.Changed != (tt.calls != "") {
					t.Errorf("changed %v", r.Changed)
				}
				after := tt.after
				if checkOnly && tt.calls != "" && !strings.HasPrefix(tt.calls, "revert") {
					after = "9" // checkOnly reports the repo's revision it would move to
				}
				if err == nil && !strings.Contains(log, "variable=after;isOutput=true]"+after+"\n") {
					t.Errorf("after is not %q:\n%s", after, log)
				}
			})
		}
	}
}

// The password is masked before anything else is written and is never an argument.
func TestPassword(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "wc")
	f := newFake(dest)
	var seen inputs
	t.Setenv("INPUT_REPO", repo)
	t.Setenv("INPUT_DEST", dest)
	t.Setenv("INPUT_USERNAME", "bob")
	t.Setenv("INPUT_PASSWORD", " s3cret ")
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	if err := run(&task.Run{}, func(in inputs) (runner, error) { seen = in; return f, nil }); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "##mz[task.setsecret] s3cret \n") || strings.Count(out.String(), "s3cret") != 1 {
		t.Errorf("log:\n%s", out.String())
	}
	if seen.pass != " s3cret " || strings.Contains(strings.Join(f.calls, " "), "s3cret") {
		t.Errorf("pass %q calls %q", seen.pass, f.calls)
	}
}

// A password in a repo URL that fails the scheme, host or parse check is not shown in the error.
func TestBadRepoNoLeak(t *testing.T) {
	for _, raw := range []string{"ftp://bob:s3cret@h/r", "https://bob:s3cret@/r", "https://bob:s3cret%zz@h/r"} {
		t.Setenv("INPUT_REPO", raw)
		t.Setenv("INPUT_DEST", filepath.Join(t.TempDir(), "wc"))
		var out bytes.Buffer
		task.Out = &out
		_, err := read()
		task.Out = io.Discard
		if err == nil || strings.Contains(err.Error()+out.String(), "s3cret") {
			t.Errorf("%s: err %v, log:\n%s", raw, err, out.String())
		}
	}
}

// The real runner gives svn the password on stdin only, and refuses an svn too old for that.
func TestRunnerOptions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a fake svn")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "svn")
	write := func(version string) {
		os.WriteFile(exe, []byte("#!/bin/sh\nif [ \"$1\" = --version ]; then echo "+version+"; exit 0; fi\necho \"$@\" > "+dir+"/args\ncat > "+dir+"/stdin\n"), 0o755)
	}
	write("1.14.5")
	in := inputs{exe: exe, user: "bob", pass: "s3cret", validateCerts: false}
	s, err := newSvn(in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.read("info", "--show-item", "url", "--", repo); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	stdin, _ := os.ReadFile(filepath.Join(dir, "stdin"))
	want := "info --non-interactive --no-auth-cache --username bob --password-from-stdin --trust-server-cert-failures=unknown-ca,cn-mismatch,expired,not-yet-valid,other --show-item url -- " + repo + "\n"
	if string(args) != want || string(stdin) != "s3cret\n" {
		t.Errorf("args %q stdin %q", args, stdin)
	}
	write("1.9.7")
	if _, err := newSvn(in); err == nil || !strings.Contains(err.Error(), "1.10") {
		t.Errorf("svn 1.9 with a password: %v", err)
	}
	in.exe = filepath.Join(dir, "nosvn")
	if _, err := newSvn(in); err == nil || !strings.Contains(err.Error(), "svn is not installed") {
		t.Errorf("missing svn: %v", err)
	}
}

func TestAtLeast(t *testing.T) {
	for v, ok := range map[string]bool{"1.14.5": true, "1.10.0": true, "1.9.7": false, "2.0": true, "0.99": false, "x": false, "1": false} {
		if atLeast(v, 1, 10) != ok {
			t.Errorf("%s", v)
		}
	}
}
