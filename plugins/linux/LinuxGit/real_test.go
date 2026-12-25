// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// These tests run the real git on throwaway repos in t.TempDir(), and skip where git is missing.

// TestMain lets the test binary stand in for the task binary as git's askpass and ssh helper.
func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "1" {
		os.Exit(helper(os.Args[1:]))
	}
	os.Exit(m.Run())
}

// gitEnv gives every git run of a test its own empty home, so no user config takes part.
func gitEnv(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com", "GIT_COMMITTER_NAME": "t",
		"GIT_COMMITTER_EMAIL": "t@example.com"} {
		t.Setenv(k, v)
	}
}

func sh(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// upstream makes a repo with a commit and tag v1 on main, then a second commit, and a branch dev.
func upstream(t *testing.T) string {
	up := filepath.Join(t.TempDir(), "up")
	os.MkdirAll(up, 0o755)
	sh(t, up, "init", "-q", "-b", "main")
	commit(t, up, "a.txt", "one")
	sh(t, up, "tag", "-a", "-m", "first", "v1")
	commit(t, up, "a.txt", "two")
	sh(t, up, "branch", "dev")
	return up
}

func commit(t *testing.T, dir, file, text string) string {
	t.Helper()
	os.WriteFile(filepath.Join(dir, file), []byte(text+"\n"), 0o644)
	sh(t, dir, "add", file)
	sh(t, dir, "commit", "-q", "-m", text)
	return sh(t, dir, "rev-parse", "HEAD")
}

// task runs the task with the real git and returns whether it changed something, its outputs and error.
func realRun(t *testing.T, checkOnly bool, in map[string]string) (bool, map[string]string, string, error) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r, newGit)
	outputs := map[string]string{}
	for _, m := range regexp.MustCompile(`variable=(\w+);isOutput=true\](.*)`).FindAllStringSubmatch(out.String(), -1) {
		outputs[m[1]] = m[2]
	}
	return r.Changed, outputs, out.String(), err
}

func want(t *testing.T, step string, changed bool, err error, wantChanged bool) {
	t.Helper()
	if err != nil || changed != wantChanged {
		t.Fatalf("%s: changed %v, error %v; want changed %v", step, changed, err, wantChanged)
	}
}

func TestRealCloneAndUpdate(t *testing.T) {
	gitEnv(t)
	up := upstream(t)
	dest := filepath.Join(t.TempDir(), "app")
	in := map[string]string{"REPO": "file://" + up, "DEST": dest}

	c, o, _, err := realRun(t, true, in)
	want(t, "checkOnly clone", c, err, true)
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("checkOnly made dest")
	}
	c, o, _, err = realRun(t, false, in)
	want(t, "clone", c, err, true)
	if o["after"] != sh(t, up, "rev-parse", "main") || sh(t, dest, "symbolic-ref", "--short", "HEAD") != "main" {
		t.Fatalf("after %q, outputs %v", o["after"], o)
	}
	c, _, _, err = realRun(t, false, in)
	want(t, "second run", c, err, false)

	next := commit(t, up, "b.txt", "three")
	c, _, _, err = realRun(t, true, in)
	want(t, "checkOnly sees the new commit", c, err, true)
	if sh(t, dest, "rev-parse", "HEAD") == next {
		t.Fatal("checkOnly moved HEAD")
	}
	c, o, _, err = realRun(t, false, in)
	want(t, "update", c, err, true)
	if o["after"] != next || sh(t, dest, "rev-parse", "HEAD") != next {
		t.Fatalf("after %q, want %q", o["after"], next)
	}
	c, _, _, err = realRun(t, false, in)
	want(t, "second update", c, err, false)

	for _, v := range []string{"v1", "dev", sh(t, up, "rev-parse", "v1^{commit}")[:10], "HEAD"} {
		in["VERSION"] = v
		c, o, _, err = realRun(t, false, in)
		want(t, "switch to "+v, c, err, true)
		c, _, _, err = realRun(t, false, in)
		want(t, "again "+v, c, err, false)
	}

	os.WriteFile(filepath.Join(dest, "a.txt"), []byte("local\n"), 0o644)
	if _, _, _, err = realRun(t, false, in); err == nil || !strings.Contains(err.Error(), "local changes") {
		t.Fatalf("local changes: %v", err)
	}
	in["FORCE"] = "true"
	c, _, _, err = realRun(t, false, in)
	want(t, "force", c, err, true)
	c, _, _, err = realRun(t, false, in)
	want(t, "force again", c, err, false)

	sh(t, dest, "remote", "set-url", "origin", "/elsewhere")
	c, o, _, err = realRun(t, false, in)
	want(t, "remote url", c, err, true)
	if o["remoteUrlChanged"] != "true" || sh(t, dest, "remote", "get-url", "origin") != "file://"+up {
		t.Fatalf("remote url not set: %v", o)
	}

	sgd := filepath.Join(t.TempDir(), "app.git")
	in["SEPARATEGITDIR"] = sgd
	c, _, _, err = realRun(t, false, in)
	want(t, "move the git folder", c, err, true)
	if fi, err := os.Stat(filepath.Join(dest, ".git")); err != nil || fi.IsDir() {
		t.Fatalf(".git is not a link file: %v", err)
	}
	c, _, _, err = realRun(t, false, in)
	want(t, "git folder again", c, err, false)
}

// A commit id that is not a branch tip is fetched by its id into a fresh shallow clone.
func TestRealShallowCommit(t *testing.T) {
	gitEnv(t)
	up := upstream(t)
	sha := sh(t, up, "rev-parse", "v1^{commit}")
	in := map[string]string{"REPO": "file://" + up, "DEST": filepath.Join(t.TempDir(), "app"), "DEPTH": "1", "VERSION": sha}
	c, o, _, err := realRun(t, false, in)
	want(t, "shallow clone of a commit", c, err, true)
	if o["after"] != sha {
		t.Fatalf("after %q, want %q", o["after"], sha)
	}
	c, _, _, err = realRun(t, false, in)
	want(t, "again", c, err, false)
}

func TestRealBareShallowArchive(t *testing.T) {
	gitEnv(t)
	up := upstream(t)
	dest := filepath.Join(t.TempDir(), "app.git")
	in := map[string]string{"REPO": "file://" + up, "DEST": dest, "BARE": "true", "DEPTH": "1"}
	c, _, _, err := realRun(t, false, in)
	want(t, "bare clone", c, err, true)
	if _, err := os.Stat(filepath.Join(dest, "shallow")); err != nil {
		t.Errorf("not a shallow clone: %v", err)
	}
	c, _, _, err = realRun(t, false, in)
	want(t, "bare again", c, err, false)
	next := commit(t, up, "c.txt", "four")
	c, o, _, err := realRun(t, false, in)
	want(t, "bare update", c, err, true)
	if o["after"] != next {
		t.Errorf("after %q, want %q", o["after"], next)
	}

	arch := filepath.Join(t.TempDir(), "app.tar.gz")
	in["ARCHIVE"], in["ARCHIVEPREFIX"] = arch, "app/"
	c, _, _, err = realRun(t, false, in)
	want(t, "archive", c, err, true)
	list, err := exec.Command("tar", "-tzf", arch).Output()
	if err != nil || !strings.Contains(string(list), "app/c.txt") {
		t.Fatalf("archive holds %q: %v", list, err)
	}
	c, _, _, err = realRun(t, false, in)
	want(t, "archive again", c, err, false)
	c, _, _, err = realRun(t, true, in)
	want(t, "archive checkOnly", c, err, false)
}

func TestRealSubmodules(t *testing.T) {
	gitEnv(t)
	// git refuses file:// submodules by default; only this test allows them.
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "protocol.file.allow")
	t.Setenv("GIT_CONFIG_VALUE_0", "always")
	lib := upstream(t)
	up := upstream(t)
	sh(t, up, "submodule", "add", "-q", "-b", "main", "file://"+lib, "lib")
	sh(t, up, "commit", "-q", "-m", "lib")
	dest := filepath.Join(t.TempDir(), "app")
	in := map[string]string{"REPO": "file://" + up, "DEST": dest}
	c, _, _, err := realRun(t, false, in)
	want(t, "clone with submodule", c, err, true)
	if b, err := os.ReadFile(filepath.Join(dest, "lib", "a.txt")); err != nil || string(b) != "two\n" {
		t.Fatalf("submodule not checked out: %q %v", b, err)
	}
	c, _, _, err = realRun(t, false, in)
	want(t, "submodule again", c, err, false)

	commit(t, lib, "a.txt", "lib moved")
	c, _, _, err = realRun(t, false, in)
	want(t, "recorded commit kept", c, err, false)
	in["TRACKSUBMODULES"] = "true"
	c, _, _, err = realRun(t, false, in)
	want(t, "track the branch", c, err, true)
	if b, _ := os.ReadFile(filepath.Join(dest, "lib", "a.txt")); string(b) != "lib moved\n" {
		t.Fatalf("submodule did not move: %q", b)
	}
	c, _, _, err = realRun(t, false, in)
	want(t, "track again", c, err, false)
}

// The password reaches git only through the askpass helper: not the clone's config, not the log.
func TestRealPassword(t *testing.T) {
	gitEnv(t)
	up := upstream(t)
	sh(t, up, "config", "http.receivepack", "false")
	exe, err := exec.LookPath("git")
	if err != nil {
		t.Skip(err)
	}
	backend := &cgi.Handler{Path: exe, Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + filepath.Dir(up), "GIT_HTTP_EXPORT_ALL=1"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || !(u == "bob" && p == "s3cr:t/x" || u == "tok123" && p == "") {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "app")
	url := strings.Replace(srv.URL, "http://", "http://bob:s3cr%3At%2Fx@", 1) + "/up"
	in := map[string]string{"REPO": url, "DEST": dest}
	c, _, log, err := realRun(t, false, in)
	want(t, "clone over http", c, err, true)
	cfg, _ := os.ReadFile(filepath.Join(dest, ".git", "config"))
	if strings.Contains(string(cfg), "s3cr") || !strings.Contains(string(cfg), "http://bob@") {
		t.Errorf("the clone's config:\n%s", cfg)
	}
	for _, l := range strings.Split(log, "\n") {
		if !strings.HasPrefix(l, "##mz[task.setsecret]") && strings.Contains(l, "s3cr") {
			t.Errorf("the password is in the log: %s", l)
		}
	}
	c, _, _, err = realRun(t, false, in)
	want(t, "http again", c, err, false)
	tokDest := filepath.Join(t.TempDir(), "tok")
	c, _, log, err = realRun(t, false, map[string]string{"REPO": strings.Replace(srv.URL, "http://", "http://tok123@", 1) + "/up", "DEST": tokDest})
	want(t, "clone with a token", c, err, true)
	cfg, _ = os.ReadFile(filepath.Join(tokDest, ".git", "config"))
	if strings.Contains(string(cfg)+strings.ReplaceAll(log, "##mz[task.setsecret]tok123\n", ""), "tok123") {
		t.Errorf("the token is in the config or the log:\n%s\n%s", cfg, log)
	}
	in["REPO"] = strings.Replace(url, "%2Fx", "nope", 1)
	if _, _, _, err = realRun(t, false, in); err == nil {
		t.Error("a wrong password worked")
	}
}

// keyFile and sshOpts reach ssh as separate arguments, with no shell in between.
func TestRealSshOptions(t *testing.T) {
	gitEnv(t)
	bin := t.TempDir()
	argsFile := filepath.Join(bin, "args")
	os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\nfor a in \"$@\"; do echo \"$a\"; done > "+argsFile+"\nexit 1\n"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	key := filepath.Join(t.TempDir(), "my key")
	os.WriteFile(key, []byte("k"), 0o600)
	in := map[string]string{"REPO": "ssh://git@host.invalid:2222/app.git", "DEST": filepath.Join(t.TempDir(), "app"),
		"KEYFILE": key, "ACCEPTNEWHOSTKEY": "true", "SSHOPTS": "-o ConnectTimeout=5"}
	if _, _, _, err := realRun(t, false, in); err == nil {
		t.Fatal("the fake ssh cannot connect, yet the task did not fail")
	}
	b, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := "-o\nBatchMode=yes\n-o\nStrictHostKeyChecking=accept-new\n-i\n" + key + "\n-o\nIdentitiesOnly=yes\n-o\nConnectTimeout=5\n"
	if !strings.HasPrefix(string(b), wantArgs) || !strings.Contains(string(b), "2222") || !strings.Contains(string(b), "git@host.invalid") {
		t.Errorf("ssh got:\n%s", b)
	}
}

func TestRealSignature(t *testing.T) {
	gitEnv(t)
	if _, err := exec.LookPath("gpg"); err != nil {
		t.Skip("gpg is not installed")
	}
	t.Setenv("GNUPGHOME", t.TempDir())
	gen := exec.Command("gpg", "--batch", "--pinentry-mode", "loopback", "--passphrase", "", "--quick-gen-key", "Test <t@example.com>", "ed25519", "sign", "never")
	if out, err := gen.CombinedOutput(); err != nil {
		t.Skipf("gpg cannot make a key here: %v %s", err, out)
	}
	out, _ := exec.Command("gpg", "--batch", "--with-colons", "--list-secret-keys").Output()
	fpr := regexp.MustCompile(`(?m)^fpr:+([0-9A-F]+):`).FindStringSubmatch(string(out))
	if fpr == nil {
		t.Fatalf("no fingerprint in %s", out)
	}
	up := upstream(t)
	sh(t, up, "-c", "user.signingkey="+fpr[1], "commit", "-q", "-S", "--allow-empty", "-m", "signed")
	dest := filepath.Join(t.TempDir(), "app")
	in := map[string]string{"REPO": "file://" + up, "DEST": dest, "VERIFYCOMMIT": "true", "GPGALLOWLIST": "AAAA0000AAAA0000"}
	if _, _, _, err := realRun(t, false, in); err == nil || !strings.Contains(err.Error(), "gpgAllowlist") {
		t.Fatalf("another key was accepted: %v", err)
	}
	os.RemoveAll(dest)
	in["GPGALLOWLIST"] = fpr[1]
	c, _, _, err := realRun(t, false, in)
	want(t, "signed by an allowed key", c, err, true)
	c, _, _, err = realRun(t, false, in)
	want(t, "signed again", c, err, false)
	in["VERSION"] = "v1" // an unsigned tag
	if _, _, _, err := realRun(t, false, in); err == nil || !strings.Contains(err.Error(), "no good signature") {
		t.Fatalf("an unsigned tag passed: %v", err)
	}
}
