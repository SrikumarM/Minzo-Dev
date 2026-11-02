// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/ytree"
	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
)

const testToken = "tok-3f9a1c77e2"

// host serves team/app from a generic-git host that takes testToken as a bearer token. Every git
// command of the returned Mirrors goes through a wrapper that appends its arguments to argv.
type host struct {
	srv   *gittest.Server
	repo  *gittest.Repo
	ms    *Mirrors
	argv  string
	ctx   context.Context
	token string
}

func newHost(t *testing.T) *host {
	t.Helper()
	srv := gittest.New(t, "Bearer "+testToken)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	h := &host{srv: srv, repo: srv.Repo(t, "team/app"), argv: filepath.Join(dir, "argv"), ctx: context.Background(), token: testToken}
	wrapper := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + h.argv + "'\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	h.ms = &Mirrors{Dir: filepath.Join(t.TempDir(), "cache"), Git: filepath.Join(dir, "git"), CAFile: srv.CAFile}
	return h
}

func (h *host) mirror(t *testing.T, id int64, token string) *Mirror {
	t.Helper()
	r, err := NewRemote(GenericGit, h.srv.URL, "team/app.git", Auth{Token: token})
	if err != nil {
		t.Fatal(err)
	}
	return h.ms.Mirror(id, r)
}

// args returns every git command line the wrapper recorded.
func (h *host) args(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(h.argv)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return string(b)
}

var userInfo = regexp.MustCompile(`://[^/\s]*@`)

func TestFetchWithToken(t *testing.T) {
	h := newHost(t)
	sha := h.repo.Commit("main", "first", map[string]string{"pipeline.yml": "steps: []\n"})
	m := h.mirror(t, 1, h.token)
	if err := m.Fetch(h.ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := m.RevParse(h.ctx, "refs/heads/main"); err != nil || got != sha {
		t.Fatalf("RevParse = %q, %v; want %s", got, err, sha)
	}
	args := h.args(t)
	if !strings.Contains(args, "fetch") || strings.Contains(args, h.token) {
		t.Errorf("git arguments must run fetch and never carry the token:\n%s", args)
	}
	authed := 0
	for _, r := range h.srv.Requests() {
		if r.Header.Get("Authorization") == "Bearer "+h.token {
			authed++
		}
	}
	if authed == 0 {
		t.Error("no request carried the token")
	}
}

func TestWrongTokenFails(t *testing.T) {
	h := newHost(t)
	h.repo.Commit("main", "first", map[string]string{"a.txt": "a"})
	m := h.mirror(t, 1, "wrong-9d8e7f")
	for name, err := range map[string]error{
		"fetch":     m.Fetch(h.ctx),
		"ls-remote": func() error { _, err := m.LsRemote(h.ctx, ""); return err }(),
	} {
		if err == nil {
			t.Fatalf("%s with a wrong token succeeded", name)
		}
		if strings.Contains(err.Error(), "wrong-9d8e7f") || userInfo.MatchString(err.Error()) {
			t.Errorf("%s error leaks a credential: %v", name, err)
		}
	}
	if strings.Contains(h.args(t), "wrong-9d8e7f") {
		t.Error("git arguments carry the token")
	}
}

func TestScrub(t *testing.T) {
	got := scrub("fatal: unable to access 'https://user:pw@host/a.git/': 401")
	if want := "fatal: unable to access 'https://host/a.git/': 401"; got != want {
		t.Errorf("scrub = %q, want %q", got, want)
	}
}

func TestReadFile(t *testing.T) {
	h := newHost(t)
	first := h.repo.Commit("main", "first", map[string]string{"pipeline.yml": "v1\n"})
	h.repo.Commit("main", "second", map[string]string{"pipeline.yml": "v2\n"})
	m := h.mirror(t, 1, h.token)
	if err := m.Fetch(h.ctx); err != nil {
		t.Fatal(err)
	}
	if b, err := m.ReadFile(h.ctx, first, "pipeline.yml"); err != nil || string(b) != "v1\n" {
		t.Errorf("ReadFile at first = %q, %v; want v1", b, err)
	}
	if _, err := m.ReadFile(h.ctx, first, "missing.yml"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadFile of a missing path = %v, want fs.ErrNotExist", err)
	}
	unknown := strings.Repeat("e", 40)
	if _, err := m.ReadFile(h.ctx, unknown, "pipeline.yml"); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadFile at a commit the mirror lacks = %v, want an error that is not fs.ErrNotExist", err)
	}
}

func TestReadFileOverLimit(t *testing.T) {
	h := newHost(t)
	size := ytree.MaxBytes + 1
	sha := h.repo.Commit("main", "big", map[string]string{"pipeline.yml": strings.Repeat("a", size)})
	m := h.mirror(t, 1, h.token)
	if err := m.Fetch(h.ctx); err != nil {
		t.Fatal(err)
	}
	if b, err := m.ReadFile(h.ctx, sha, "pipeline.yml"); err == nil || !strings.Contains(err.Error(), strconv.Itoa(size)) {
		t.Fatalf("ReadFile of a %d-byte file = %d bytes, %v; want an error naming the size", size, len(b), err)
	}
	if args := h.args(t); strings.Contains(args, "cat-file blob") || strings.Contains(args, "cat-file --batch\n") {
		t.Errorf("the file was read:\n%s", args)
	}
}

func TestEnsureCommit(t *testing.T) {
	h := newHost(t)
	h.repo.Commit("main", "first", map[string]string{"a.txt": "a"})
	m := h.mirror(t, 1, h.token)
	if err := m.Fetch(h.ctx); err != nil {
		t.Fatal(err)
	}
	later := h.repo.Commit("feature", "later", map[string]string{"b.txt": "b"})
	if err := m.EnsureCommit(h.ctx, later, nil); err != nil {
		t.Fatal(err)
	}
	if ok, err := m.HasCommit(h.ctx, later); !ok || err != nil {
		t.Errorf("HasCommit after EnsureCommit = %v, %v", ok, err)
	}
	unknown := strings.Repeat("e", 40)
	err := m.EnsureCommit(h.ctx, unknown, nil)
	if err == nil || !strings.Contains(err.Error(), "team/app.git") || !strings.Contains(err.Error(), unknown) {
		t.Errorf("EnsureCommit of an unknown SHA = %v, want an error naming the repository and SHA", err)
	}
}

func TestEnsureCommitFetchesPullRef(t *testing.T) {
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+testToken))
	srv := gittest.New(t, basic)
	repo := srv.Repo(t, "acme/app")
	repo.Commit("main", "first", map[string]string{"a.txt": "a"})
	head := repo.Commit("topic", "pr head", map[string]string{"b.txt": "b"})
	repo.SetRef("refs/pull/7/head", head)
	repo.SetRef("refs/heads/topic", "")
	r, err := NewRemote(GitHub, srv.URL, "acme/app", Auth{Token: testToken})
	if err != nil {
		t.Fatal(err)
	}
	m := (&Mirrors{Dir: t.TempDir(), CAFile: srv.CAFile}).Mirror(1, r)
	ctx := context.Background()
	if err := m.EnsureCommit(ctx, head, &PullRequest{Number: 7, Source: "refs/heads/topic"}); err != nil {
		t.Fatal(err)
	}
	if got, err := m.RevParse(ctx, "refs/ci/pr/7"); err != nil || got != head {
		t.Errorf("refs/ci/pr/7 = %q, %v; want %s", got, err, head)
	}
}

func TestAnnotatedTag(t *testing.T) {
	h := newHost(t)
	sha := h.repo.Commit("main", "first", map[string]string{"a.txt": "a"})
	tag := h.repo.Tag("v1.0", sha)
	m := h.mirror(t, 1, h.token)
	refs, err := m.LsRemote(h.ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"refs/heads/main": sha, "refs/tags/v1.0": tag}; !reflect.DeepEqual(refs, want) {
		t.Errorf("LsRemote = %v, want %v", refs, want)
	}
	one, err := m.LsRemote(h.ctx, "refs/tags/v1.0")
	if err != nil || !reflect.DeepEqual(one, map[string]string{"refs/tags/v1.0": tag}) {
		t.Errorf("LsRemote of one ref = %v, %v", one, err)
	}
	if err := m.Fetch(h.ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := m.RevParse(h.ctx, tag); err != nil || got != sha {
		t.Errorf("RevParse of the tag object = %q, %v; want the commit %s", got, err, sha)
	}
}

func TestHistoryReads(t *testing.T) {
	h := newHost(t)
	base := h.repo.Commit("main", "base", map[string]string{"a.txt": "a", "b.txt": "b"})
	h.repo.SetRef("refs/heads/feature", base)
	feature := h.repo.Commit("feature", "Change b\n\nBody text.", map[string]string{"b.txt": "b2", "c/d.txt": "d"})
	main := h.repo.Commit("main", "main moves", map[string]string{"a.txt": "a2"})
	m := h.mirror(t, 1, h.token)
	if err := m.Fetch(h.ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := m.ChangedPaths(h.ctx, base, feature); err != nil || !reflect.DeepEqual(got, []string{"b.txt", "c/d.txt"}) {
		t.Errorf("ChangedPaths = %q, %v", got, err)
	}
	if got, err := m.MergeBase(h.ctx, feature, main); err != nil || got != base {
		t.Errorf("MergeBase = %q, %v; want %s", got, err, base)
	}
	root := h.repo.Commit("orphan", "unrelated", map[string]string{"z.txt": "z"})
	if err := m.EnsureCommit(h.ctx, root, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := m.MergeBase(h.ctx, feature, root); err != nil || got != "" {
		t.Errorf("MergeBase of unrelated commits = %q, %v; want none", got, err)
	}
	c, err := m.Commit(h.ctx, feature)
	if want := (Commit{Subject: "Change b", Body: "Body text.", AuthorName: "Test Author", AuthorEmail: "author@example.com", Parent: base}); err != nil || c != want {
		t.Errorf("Commit = %+v, %v; want %+v", c, err, want)
	}
	if got, err := m.Branches(h.ctx); err != nil || !reflect.DeepEqual(got, map[string]string{
		"refs/heads/main": main, "refs/heads/feature": feature, "refs/heads/orphan": root,
	}) {
		t.Errorf("Branches = %v, %v", got, err)
	}
}

func TestConcurrentFetches(t *testing.T) {
	h := newHost(t)
	h.repo.Commit("main", "first", map[string]string{"a.txt": "a"})
	m := h.mirror(t, 1, h.token)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { errs[i] = m.Fetch(h.ctx) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("fetch %d: %v", i, err)
		}
	}
}

func TestUntrustedArgumentsRefused(t *testing.T) {
	h := newHost(t)
	sha := h.repo.Commit("main", "first", map[string]string{"a.txt": "a"})
	m := h.mirror(t, 1, h.token)
	if err := m.Fetch(h.ctx); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	bad := "--upload-pack=touch " + out
	for name, err := range map[string]error{
		"RevParse ref":     func() error { _, err := m.RevParse(h.ctx, "--output="+out); return err }(),
		"LsRemote ref":     func() error { _, err := m.LsRemote(h.ctx, "--output="+out); return err }(),
		"EnsureCommit sha": m.EnsureCommit(h.ctx, bad, nil),
		"ReadFile sha":     func() error { _, err := m.ReadFile(h.ctx, bad, "a.txt"); return err }(),
		"ChangedPaths sha": func() error { _, err := m.ChangedPaths(h.ctx, sha, "--output="+out); return err }(),
		"MergeBase sha":    func() error { _, err := m.MergeBase(h.ctx, bad, sha); return err }(),
		"Commit sha":       func() error { _, err := m.Commit(h.ctx, "--output="+out); return err }(),
		"HasCommit sha":    func() error { _, err := m.HasCommit(h.ctx, bad); return err }(),
	} {
		if err == nil {
			t.Errorf("%s: an option-like value was accepted", name)
		}
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("git wrote the file named by an option-like value")
	}
	if args := h.args(t); strings.Contains(args, "--output") || strings.Contains(args, "--upload-pack") {
		t.Errorf("an option-like value reached git:\n%s", args)
	}
}
