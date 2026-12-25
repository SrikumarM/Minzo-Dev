// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

const (
	shaA = "1111111111111111111111111111111111111111"
	shaB = "2222222222222222222222222222222222222222"
	shaT = "3333333333333333333333333333333333333333" // the commit tag v1 points to
	repo = "https://git.example/app.git"
)

// fake answers git's reads from its fields and records every change it runs.
type fake struct {
	ls        string            // the ls-remote listing
	revs      map[string]string // what rev-parse finds
	fetched   map[string]string // what a fetch adds to revs
	branch    string
	url       string
	noRemote  bool
	status    string
	gitDir    string
	sub       string
	verifyErr error
	verifyRaw string
	calls     []string
}

func newFake() *fake {
	return &fake{
		ls:     "ref: refs/heads/main\tHEAD\n" + shaB + "\tHEAD\n" + shaB + "\trefs/heads/main\n" + shaA + "\trefs/heads/old\n" + "4444444444444444444444444444444444444444\trefs/tags/v1\n" + shaT + "\trefs/tags/v1^{}\n",
		revs:   map[string]string{"HEAD": shaB, "refs/remotes/origin/main": shaB, "refs/heads/main": shaB},
		branch: "main",
		url:    repo,
	}
}

func (f *fake) read(args ...string) (string, string, error) {
	a := args
	if a[0] == "-C" {
		a = a[2:]
	}
	switch a[0] {
	case "ls-remote":
		return f.ls, "", nil
	case "rev-parse":
		if a[1] == "--absolute-git-dir" {
			return f.gitDir + "\n", "", nil
		}
		if s, ok := f.revs[strings.TrimSuffix(a[len(a)-1], "^{commit}")]; ok {
			return s + "\n", "", nil
		}
		return "", "", errors.New("needed a single revision")
	case "symbolic-ref":
		return f.branch + "\n", "", nil
	case "remote":
		if f.noRemote {
			return "", "", errors.New("No such remote")
		}
		return f.url + "\n", "", nil
	case "status":
		return f.status, "", nil
	case "submodule":
		if a[1] == "status" {
			return f.sub, "", nil
		}
		f.calls = append(f.calls, "read "+strings.Join(a, " "))
		return "", "", nil
	case "verify-commit", "verify-tag":
		return "", f.verifyRaw, f.verifyErr
	case "diff":
		return " a.txt | 1 +\n", "", nil
	case "archive":
		for _, x := range a {
			if p, ok := strings.CutPrefix(x, "--output="); ok {
				return "", "", os.WriteFile(p, []byte("archive of "+a[len(a)-1]), 0o600)
			}
		}
	}
	return "", "", nil
}

func (f *fake) change(r *task.Run, args ...string) error {
	return r.Change("run git "+strings.Join(args, " "), func() error {
		a := args
		if a[0] == "-C" {
			a = a[2:]
		}
		f.calls = append(f.calls, strings.Join(a, " "))
		if a[0] == "fetch" {
			for k, v := range f.fetched {
				f.revs[k] = v
			}
		}
		return nil
	})
}

// try runs the task on f with the inputs over a repo and dest base and returns the log.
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

// clone makes dest look like a clone with a working tree.
func clone(t *testing.T) string {
	dest := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(filepath.Join(dest, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dest
}

func TestClone(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "app")
	f := newFake()
	r, log, err := try(t, f, false, map[string]string{"REPO": repo, "DEST": dest})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"clone --no-checkout --branch main -- " + repo + " " + dest,
		"checkout --quiet --force -B main refs/remotes/origin/main --"}
	if !r.Changed || strings.Join(f.calls, "|") != strings.Join(want, "|") {
		t.Errorf("changed %v calls %q, want %q", r.Changed, f.calls, want)
	}
	if !strings.Contains(log, "variable=after;isOutput=true]"+shaB) || !strings.Contains(log, "variable=before;isOutput=true]\n") {
		t.Errorf("outputs not set:\n%s", log)
	}
}

func TestCloneOptions(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "app")
	f := newFake()
	f.revs["refs/heads/old"] = shaA
	_, _, err := try(t, f, false, map[string]string{"REPO": repo, "DEST": dest, "VERSION": "old", "BARE": "true", "REMOTE": "up",
		"DEPTH": "1", "SINGLEBRANCH": "false", "REFERENCE": "/srv/cache.git"})
	if err != nil {
		t.Fatal(err)
	}
	want := "clone --bare --origin up --depth 1 --no-single-branch --branch old --reference /srv/cache.git -- " + repo + " " + dest
	if strings.Join(f.calls, "|") != want {
		t.Errorf("calls %q, want %q", f.calls, want)
	}
}

func TestCloneCheckOnly(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "app")
	f := newFake()
	r, log, err := try(t, f, true, map[string]string{"REPO": repo, "DEST": dest})
	if err != nil || !r.Changed || len(f.calls) != 0 || !strings.Contains(log, "Would run git clone") {
		t.Errorf("err %v changed %v calls %q log:\n%s", err, r.Changed, f.calls, log)
	}
	if _, err := os.Stat(dest); err == nil {
		t.Error("checkOnly made dest")
	}
}

func TestCloneFalse(t *testing.T) {
	f := newFake()
	r, _, err := try(t, f, false, map[string]string{"REPO": repo, "DEST": filepath.Join(t.TempDir(), "app"), "CLONE": "false"})
	if err != nil || r.Changed || len(f.calls) != 0 {
		t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
	}
}

func TestUpToDate(t *testing.T) {
	for _, v := range []string{"", "main", "v1", shaB, shaB[:7]} {
		t.Run(v, func(t *testing.T) {
			f := newFake()
			if v == "v1" {
				f.revs["HEAD"] = shaT
				f.branch = ""
			}
			r, log, err := try(t, f, false, map[string]string{"REPO": repo, "DEST": clone(t), "VERSION": v})
			if err != nil || r.Changed || len(f.calls) != 0 {
				t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
			}
			if !strings.Contains(log, "variable=remoteUrlChanged;isOutput=true]false") {
				t.Errorf("remoteUrlChanged not false:\n%s", log)
			}
		})
	}
}

func TestUpdate(t *testing.T) {
	tests := []struct {
		name    string
		in      map[string]string
		prep    func(f *fake)
		calls   string
		wantErr string
	}{
		{"new commit on the branch", nil, func(f *fake) {
			f.revs["HEAD"] = shaA
		}, "fetch --quiet -- origin +refs/heads/main:refs/remotes/origin/main|checkout --quiet -B main refs/remotes/origin/main --", ""},
		{"same commit, other branch", map[string]string{"VERSION": "main"}, func(f *fake) { f.branch = "dev" },
			"fetch --quiet -- origin +refs/heads/main:refs/remotes/origin/main|checkout --quiet -B main refs/remotes/origin/main --", ""},
		{"tag", map[string]string{"VERSION": "v1"}, func(f *fake) { f.fetched = map[string]string{"refs/tags/v1": shaT} },
			"fetch --quiet -- origin +refs/tags/v1:refs/tags/v1|checkout --quiet --detach " + shaT + " --", ""},
		{"commit already fetched", map[string]string{"VERSION": shaA}, func(f *fake) { f.revs[shaA] = shaA },
			"checkout --quiet --detach " + shaA + " --", ""},
		{"commit not fetched", map[string]string{"VERSION": "abcdef12"}, func(f *fake) {
			f.fetched = map[string]string{"abcdef12": "abcdef1200000000000000000000000000000000"}
		}, "fetch --quiet -- origin +refs/heads/*:refs/remotes/origin/* +refs/tags/*:refs/tags/*|checkout --quiet --detach abcdef1200000000000000000000000000000000 --", ""},
		{"full commit id, shallow", map[string]string{"VERSION": "abcdef1200000000000000000000000000000000", "DEPTH": "3"}, func(f *fake) {
			f.fetched = map[string]string{"abcdef1200000000000000000000000000000000": "abcdef1200000000000000000000000000000000"}
		}, "fetch --quiet --depth 3 -- origin abcdef1200000000000000000000000000000000|checkout --quiet --detach abcdef1200000000000000000000000000000000 --", ""},
		{"commit nowhere", map[string]string{"VERSION": "abcdef12"}, nil,
			"fetch --quiet -- origin +refs/heads/*:refs/remotes/origin/* +refs/tags/*:refs/tags/*", "not in"},
		{"extra refspec", map[string]string{"REFSPEC": "+refs/pull/*:refs/remotes/origin/pull/*"}, func(f *fake) { f.revs["HEAD"] = shaA },
			"fetch --quiet -- origin +refs/heads/main:refs/remotes/origin/main +refs/pull/*:refs/remotes/origin/pull/*|checkout --quiet -B main refs/remotes/origin/main --", ""},
		{"local changes", nil, func(f *fake) { f.status = " M a.txt\n"; f.revs["HEAD"] = shaA }, "", "local changes"},
		{"local changes forced", map[string]string{"FORCE": "true"}, func(f *fake) { f.status = " M a.txt\n" }, "reset --hard --quiet", ""},
		{"local changes, no update", map[string]string{"UPDATE": "false"}, func(f *fake) { f.status = " M a.txt\n"; f.revs["HEAD"] = shaA }, "", ""},
		{"remote url moved", nil, func(f *fake) { f.url = "https://old.example/app.git" }, "remote set-url -- origin " + repo, ""},
		{"remote missing", nil, func(f *fake) { f.noRemote = true }, "remote add -- origin " + repo, ""},
		{"no update", map[string]string{"UPDATE": "false"}, func(f *fake) { f.revs["HEAD"] = shaA; f.url = "x" }, "", ""},
		{"version not in repo", map[string]string{"VERSION": "nope"}, nil, "", "not a branch, tag or commit"},
		{"git dir moved", map[string]string{"SEPARATEGITDIR": "/srv/app.git"}, func(f *fake) { f.gitDir = "/x/app/.git" }, "init --separate-git-dir=/srv/app.git", ""},
		{"git dir in place", map[string]string{"SEPARATEGITDIR": "/srv/app.git"}, func(f *fake) { f.gitDir = "/srv/app.git" }, "", ""},
		{"signature bad", map[string]string{"VERIFYCOMMIT": "true"}, func(f *fake) { f.revs["HEAD"] = shaA; f.verifyErr = errors.New("no signature") },
			"fetch --quiet -- origin +refs/heads/main:refs/remotes/origin/main", "no good signature"},
		{"signature allowed", map[string]string{"VERIFYCOMMIT": "true", "GPGALLOWLIST": "ABCD 1234 ABCD 1234"}, func(f *fake) {
			f.verifyRaw = "[GNUPG:] NEWSIG\n[GNUPG:] VALIDSIG FFFF0000FFFF0000 2026-01-01 0 0 4 0 1 8 00 ABCD1234ABCD1234\n"
		}, "", ""},
		{"signature by another key", map[string]string{"VERIFYCOMMIT": "true", "GPGALLOWLIST": "ABCD1234ABCD1234"}, func(f *fake) {
			f.verifyRaw = "[GNUPG:] VALIDSIG FFFF0000FFFF0000 2026-01-01 0 0 4 0 1 8 00 FFFF0000FFFF0000\n"
		}, "", "not signed by a key of gpgAllowlist"},
		{"diff logged", map[string]string{"DIFF": "true"}, func(f *fake) { f.revs["HEAD"] = shaA },
			"fetch --quiet -- origin +refs/heads/main:refs/remotes/origin/main|checkout --quiet -B main refs/remotes/origin/main --", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake()
			if tt.prep != nil {
				tt.prep(f)
			}
			in := map[string]string{"REPO": repo, "DEST": clone(t)}
			for k, v := range tt.in {
				in[k] = v
			}
			r, log, err := try(t, f, false, in)
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("error %v, want %q", err, tt.wantErr)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls {
				t.Errorf("calls %q\nwant  %q", got, tt.calls)
			}
			if r.Changed != (tt.calls != "") {
				t.Errorf("changed %v", r.Changed)
			}
			if tt.name == "diff logged" && !strings.Contains(log, "a.txt | 1 +") {
				t.Errorf("no diff in the log:\n%s", log)
			}
			// The same inputs in checkOnly make no call and report the same change.
			f2 := newFake()
			if tt.prep != nil {
				tt.prep(f2)
			}
			r2, _, err2 := try(t, f2, true, in)
			if len(f2.calls) != 0 || err2 == nil && r2.Changed != (tt.calls != "") {
				t.Errorf("checkOnly: changed %v calls %q err %v", r2.Changed, f2.calls, err2)
			}
		})
	}
}

func TestBareUpdate(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "app.git")
	for _, d := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(dest, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dest, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := newFake()
	f.revs["refs/heads/main"] = shaA
	f.fetched = map[string]string{"refs/heads/main": shaB}
	r, log, err := try(t, f, false, map[string]string{"REPO": repo, "DEST": dest, "BARE": "true"})
	if err != nil || !r.Changed || strings.Join(f.calls, "|") != "fetch --quiet -- origin +refs/heads/main:refs/heads/main" {
		t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
	}
	if !strings.Contains(log, "variable=before;isOutput=true]"+shaA) || !strings.Contains(log, "variable=after;isOutput=true]"+shaB) {
		t.Errorf("before/after wrong:\n%s", log)
	}
	f = newFake()
	if r, _, err := try(t, f, false, map[string]string{"REPO": repo, "DEST": dest, "BARE": "false"}); err == nil || r.Changed {
		t.Errorf("a bare repo with bare false: err %v", err)
	}
}

func TestSubmodules(t *testing.T) {
	for _, tt := range []struct {
		name, sub, in, calls string
		changed              bool
	}{
		{"in step", " " + shaA + " lib (heads/main)\n", "", "", false},
		{"not checked out", "-" + shaA + " lib\n", "", "submodule update --init --recursive --quiet", true},
		{"at another commit", "+" + shaA + " lib\n", "", "submodule update --init --recursive --quiet", true},
		{"tracked, nothing new", "+" + shaA + " lib\n", "true", "read submodule update --init --recursive --remote --quiet", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dest := clone(t)
			if err := os.WriteFile(filepath.Join(dest, ".gitmodules"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			f := newFake()
			f.sub = tt.sub
			r, _, err := try(t, f, false, map[string]string{"REPO": repo, "DEST": dest, "TRACKSUBMODULES": tt.in})
			if err != nil || r.Changed != tt.changed || strings.Join(f.calls, "|") != tt.calls {
				t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
			}
		})
	}
}

func TestArchive(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "app.tar.gz")
	in := map[string]string{"REPO": repo, "DEST": clone(t), "ARCHIVE": out, "ARCHIVEPREFIX": "app/"}
	r, _, err := try(t, newFake(), false, in)
	if b, _ := os.ReadFile(out); err != nil || !r.Changed || string(b) != "archive of "+shaB {
		t.Fatalf("first run: err %v changed %v file %q", err, r.Changed, b)
	}
	if r, _, err := try(t, newFake(), false, in); err != nil || r.Changed {
		t.Errorf("second run: err %v changed %v", err, r.Changed)
	}
	if r, _, err := try(t, newFake(), true, in); err != nil || r.Changed {
		t.Errorf("checkOnly: err %v changed %v", err, r.Changed)
	}
	os.WriteFile(out, []byte("old"), 0o644)
	if r, _, err := try(t, newFake(), true, in); err != nil || !r.Changed {
		t.Errorf("checkOnly, file differs: err %v changed %v", err, r.Changed)
	}
	if b, _ := os.ReadFile(out); string(b) != "old" {
		t.Error("checkOnly wrote the archive")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("left files behind: %v", entries)
	}
}

// The password in repo is masked before anything else is written, and git never gets it in a URL.
func TestPasswordMasked(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "app")
	f := newFake()
	var seen inputs
	t.Setenv("INPUT_REPO", "https://bob:p%40ss@git.example/app.git")
	t.Setenv("INPUT_DEST", dest)
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	err := run(&task.Run{}, func(in inputs) (runner, error) { seen = in; return f, nil })
	if err != nil {
		t.Fatal(err)
	}
	log := out.String()
	if !strings.HasPrefix(log, "##mz[task.setsecret]p%2540ss\n##mz[task.setsecret]p@ss\n") {
		t.Errorf("the password is not masked first:\n%s", log)
	}
	if seen.user != "bob" || seen.pass != "p@ss" || seen.repo != "https://bob@git.example/app.git" {
		t.Errorf("got user %q pass %q repo %q", seen.user, seen.pass, seen.repo)
	}
	rest := strings.SplitN(log, "\n", 3)[2]
	if strings.Contains(rest, "p@ss") || strings.Contains(rest, "p%40ss") || strings.Contains(strings.Join(f.calls, " "), "p@ss") {
		t.Errorf("the password reached the log or git:\n%s\n%q", rest, f.calls)
	}
}

// A token alone in an https URL is a secret too: masked first, and out of the URL git gets.
func TestTokenMasked(t *testing.T) {
	f := newFake()
	var seen inputs
	t.Setenv("INPUT_REPO", "https://tok123@git.example/app.git")
	t.Setenv("INPUT_DEST", filepath.Join(t.TempDir(), "app"))
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	if err := run(&task.Run{}, func(in inputs) (runner, error) { seen = in; return f, nil }); err != nil {
		t.Fatal(err)
	}
	if seen.repo != "https://git.example/app.git" || seen.user != "tok123" || seen.pass != "" {
		t.Errorf("repo %q user %q pass %q", seen.repo, seen.user, seen.pass)
	}
	lines := strings.Split(out.String(), "\n")
	if lines[0] != "##mz[task.setsecret]tok123" || strings.Contains(strings.Join(lines[1:], "\n")+strings.Join(f.calls, " "), "tok123") {
		t.Errorf("the token leaked:\n%s\n%q", out.String(), f.calls)
	}
}

// A password in a URL that is not one, such as an scp-like form or a scheme typo, never reaches an error or the log.
func TestMalformedRepoNoLeak(t *testing.T) {
	for _, raw := range []string{"https:/bob:s3cret@git.example/app.git", "bob:s3cret@git.example:app.git", "https//bob:s3cret@git.example/app.git"} {
		f := newFake()
		t.Setenv("INPUT_REPO", raw)
		t.Setenv("INPUT_DEST", filepath.Join(t.TempDir(), "app"))
		var out bytes.Buffer
		task.Out = &out
		err := run(&task.Run{}, func(inputs) (runner, error) { return f, nil })
		task.Out = io.Discard
		if err == nil || strings.Contains(err.Error()+out.String()+strings.Join(f.calls, " "), "s3cret") || len(f.calls) > 0 {
			t.Errorf("%s: err %v, calls %q, log:\n%s", raw, err, f.calls, out.String())
		}
	}
}

func TestMissingGit(t *testing.T) {
	t.Setenv("INPUT_REPO", repo)
	t.Setenv("INPUT_DEST", filepath.Join(t.TempDir(), "app"))
	t.Setenv("INPUT_EXECUTABLE", "/nonexistent/git")
	task.Out = io.Discard
	err := run(&task.Run{}, newGit)
	if err == nil || !strings.Contains(err.Error(), "git is not installed") {
		t.Errorf("err %v", err)
	}
}

func TestDestNotARepo(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "app")
	os.MkdirAll(dest, 0o755)
	os.WriteFile(filepath.Join(dest, "x"), nil, 0o644)
	f := newFake()
	if _, _, err := try(t, f, false, map[string]string{"REPO": repo, "DEST": dest}); err == nil || !strings.Contains(err.Error(), "not a git repo") || len(f.calls) != 0 {
		t.Errorf("err %v calls %q", err, f.calls)
	}
}

func TestSshArgs(t *testing.T) {
	key := filepath.Join(t.TempDir(), "id")
	os.WriteFile(key, []byte("k"), 0o600)
	t.Setenv("INPUT_ACCEPTNEWHOSTKEY", "true")
	t.Setenv("INPUT_KEYFILE", key)
	t.Setenv("INPUT_SSHOPTS", "-o ConnectTimeout=5  -p 2222")
	a, err := sshArgs()
	want := "-o StrictHostKeyChecking=accept-new -i " + key + " -o IdentitiesOnly=yes -o ConnectTimeout=5 -p 2222"
	if err != nil || strings.Join(a, " ") != want {
		t.Errorf("got %q %v, want %q", a, err, want)
	}
}

func TestHelperAskpass(t *testing.T) {
	t.Setenv(userEnv, "bob")
	t.Setenv(passEnv, "s3cret")
	r, w, _ := os.Pipe()
	old := os.Stdout
	os.Stdout = w
	helper([]string{"Username for 'https://git.example': "})
	helper([]string{"Password for 'https://bob@git.example': "})
	os.Stdout = old
	w.Close()
	b, _ := io.ReadAll(r)
	if string(b) != "bob\ns3cret\n" {
		t.Errorf("askpass wrote %q", b)
	}
}
