// SPDX-License-Identifier: Apache-2.0

// Package gittest serves real git repositories over HTTPS for tests (KTD18). The server runs
// git http-backend behind httptest.NewTLSServer and refuses every request whose Authorization
// header is not the configured one. Commits use a fixed identity and date, so the same files on
// the same parent always give the same SHA.
package gittest

import (
	"bytes"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"minzo.dev/minzo/internal/safedial"
)

// Server is a git host on a local TLS port.
type Server struct {
	// URL is the base address, such as https://127.0.0.1:41234. A repository named team/app is
	// served at URL/team/app.git.
	URL string
	// Root holds the bare repositories.
	Root string
	// CAFile is a PEM file with the server's certificate, for a git client to trust.
	CAFile string

	srv      *httptest.Server
	mu       sync.Mutex
	reqs     []Request
	apiToken string
	limited  bool
}

// Request is one request the server received.
type Request struct {
	Method, Path, Query string
	Header              http.Header
}

// New starts a server that answers 401 to a request whose Authorization header is not auth; an
// empty auth serves only requests without one. It skips the test when git is not installed.
func New(t testing.TB, auth string) *Server {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH; run the tests through scripts/dev.sh")
	}
	// The server listens on loopback, which the server's outbound guard refuses; a test of the guard
	// turns it back on itself.
	safedial.SetForTest(true)
	s := &Server{Root: t.TempDir()}
	backend := &cgi.Handler{
		Path: filepath.Join(strings.TrimSpace(git(t, "", nil, "--exec-path")), "git-http-backend"),
		// Partial clones work, as on the common hosts.
		Env: []string{"GIT_PROJECT_ROOT=" + s.Root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=uploadpack.allowFilter", "GIT_CONFIG_VALUE_0=true"},
	}
	s.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.reqs = append(s.reqs, Request{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Clone()})
		s.mu.Unlock()
		if s.serveAPI(w, r) {
			return
		}
		if r.Header.Get("Authorization") != auth {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.ContentLength < 0 {
			// net/http/cgi refuses chunked request bodies, which git sends for large requests.
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			r.Body, r.ContentLength, r.TransferEncoding = io.NopCloser(bytes.NewReader(body)), int64(len(body)), nil
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(s.srv.Close)
	s.URL = s.srv.URL
	s.CAFile = filepath.Join(t.TempDir(), "ca.pem")
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.srv.Certificate().Raw})
	if err := os.WriteFile(s.CAFile, ca, 0o600); err != nil {
		t.Fatal(err)
	}
	return s
}

// Client returns an HTTP client that trusts the server.
func (s *Server) Client() *http.Client { return s.srv.Client() }

// Requests returns the requests received so far.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.reqs...)
}

// Repo is a bare repository on the server. Its commits are built in a scratch repository and
// pushed, so hooks in the served repository run.
type Repo struct {
	t testing.TB
	// Path is the served bare repository.
	Path string
	work string
}

// Repo creates the bare repository name, a path such as team/app, with main as its HEAD.
func (s *Server) Repo(t testing.TB, name string) *Repo {
	t.Helper()
	r := &Repo{t: t, Path: filepath.Join(s.Root, filepath.FromSlash(name)+".git"), work: t.TempDir()}
	git(t, "", nil, "init", "--quiet", "--bare", "--initial-branch=main", r.Path)
	git(t, "", nil, "init", "--quiet", "--bare", r.work)
	return r
}

// Commit writes files over the head of branch, or as a root commit when branch does not exist,
// pushes the new commit to branch and returns its SHA.
func (r *Repo) Commit(branch, message string, files map[string]string) string {
	r.t.Helper()
	ref := "refs/heads/" + branch
	parent := strings.TrimSpace(git(r.t, r.Path, nil, "for-each-ref", "--format=%(objectname)", ref))
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(r.work, "mz-index")}
	if parent == "" {
		git(r.t, r.work, env, "read-tree", "--empty")
	} else {
		git(r.t, r.work, env, "read-tree", parent)
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var index strings.Builder
	for _, name := range names {
		blob := gitIn(r.t, r.work, nil, files[name], "hash-object", "-w", "--stdin")
		index.WriteString("100644 " + strings.TrimSpace(blob) + "\t" + name + "\n")
	}
	gitIn(r.t, r.work, env, index.String(), "update-index", "--index-info")
	args := []string{"commit-tree", strings.TrimSpace(git(r.t, r.work, env, "write-tree")), "-m", message}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	sha := strings.TrimSpace(git(r.t, r.work, nil, args...))
	r.SetRef(ref, sha)
	return sha
}

// Tag creates an annotated tag of sha, pushes it to refs/tags/name and returns the tag object's
// SHA.
func (r *Repo) Tag(name, sha string) string {
	r.t.Helper()
	git(r.t, r.work, nil, "tag", "--force", "--annotate", "--message", name, name, sha)
	tag := strings.TrimSpace(git(r.t, r.work, nil, "rev-parse", "refs/tags/"+name))
	r.SetRef("refs/tags/"+name, tag)
	return tag
}

// SetRef force-pushes sha to ref, such as refs/pull/7/head; an empty sha deletes ref.
func (r *Repo) SetRef(ref, sha string) {
	r.t.Helper()
	spec := "+" + sha + ":" + ref
	if sha == "" {
		spec = ":" + ref
	}
	git(r.t, r.work, nil, "push", "--quiet", r.Path, spec)
}

// fixed keeps the host's git configuration out and pins the identity and date of every commit.
var fixed = []string{
	"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
	"GIT_AUTHOR_NAME=Test Author", "GIT_AUTHOR_EMAIL=author@example.com", "GIT_AUTHOR_DATE=2026-01-01T00:00:00Z",
	"GIT_COMMITTER_NAME=Test Author", "GIT_COMMITTER_EMAIL=author@example.com", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z",
}

func git(t testing.TB, dir string, env []string, args ...string) string {
	t.Helper()
	return gitIn(t, dir, env, "", args...)
}

// gitIn runs git in the repository dir ("" for none) with stdin and returns its stdout.
func gitIn(t testing.TB, dir string, env []string, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Env = append(append(os.Environ(), fixed...), env...)
	if dir != "" {
		cmd.Env = append(cmd.Env, "GIT_DIR="+dir)
	}
	cmd.Stdin = strings.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, stderr.String())
	}
	return string(out)
}
