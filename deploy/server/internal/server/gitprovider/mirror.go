// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"minzo.dev/minzo/internal/pipeline/ytree"
	"minzo.dev/minzo/internal/safedial"
)

// Mirrors holds one replica's bare mirrors, one per repository, at Dir/<repositoryId>.git (KTD7).
type Mirrors struct {
	// Dir is MZ_GIT_CACHE_DIR.
	Dir string
	// Git is the git binary [git].
	Git string
	// Timeout bounds each git command [10 min].
	Timeout time.Duration
	// CAFile, when set, is the only CA git trusts for HTTPS (http.sslCAInfo). Tests set it to
	// their server's certificate; production leaves it empty.
	CAFile string

	mu    sync.Mutex
	locks map[int64]*sync.Mutex
}

// Mirror is the mirror of one repository, fetched from its remote with the remote's credentials.
type Mirror struct {
	// Path is the bare repository folder.
	Path   string
	ms     *Mirrors
	remote Remote
	lock   *sync.Mutex // serializes fetches of this repository on this replica
	lazy   bool        // a partial clone (FetchBranchTree): local reads may fetch file contents
}

// Mirror returns the mirror of repository id. It creates nothing until a fetch.
func (ms *Mirrors) Mirror(id int64, remote Remote) *Mirror {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if ms.locks == nil {
		ms.locks = map[int64]*sync.Mutex{}
	}
	if ms.locks[id] == nil {
		ms.locks[id] = new(sync.Mutex)
	}
	return &Mirror{Path: filepath.Join(ms.Dir, strconv.FormatInt(id, 10)+".git"), ms: ms, remote: remote, lock: ms.locks[id]}
}

// Fetch updates every branch and tag from the host, pruning those the host deleted.
func (m *Mirror) Fetch(ctx context.Context) error {
	m.lock.Lock()
	defer m.lock.Unlock()
	if err := m.create(ctx); err != nil {
		return err
	}
	return m.fetch(ctx, true, headsAndTags...)
}

var headsAndTags = []string{"+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*"}

// EnsureCommit makes sure the mirror holds commit sha. It fetches what it lacks in the order of
// KTD7: every branch and tag, then the head ref of pull, when not nil, into refs/ci/pr/<number>,
// then the SHA itself. A commit the host does not have is an error naming the repository and the
// SHA (R10).
func (m *Mirror) EnsureCommit(ctx context.Context, sha string, pull *PullRequest) error {
	if !ValidSHA(sha) {
		return fmt.Errorf("invalid commit SHA %q", sha)
	}
	have := func() bool { ok, _ := m.HasCommit(ctx, sha); return ok }
	if m.exists() && have() {
		return nil
	}
	m.lock.Lock()
	defer m.lock.Unlock()
	if err := m.create(ctx); err != nil {
		return err
	}
	if have() {
		return nil
	}
	if err := m.fetch(ctx, true, headsAndTags...); err != nil {
		return err
	}
	if have() {
		return nil
	}
	if pull != nil {
		if ref := PullHeadRef(m.remote.Kind, pull.Number, pull.Source); pull.Number > 0 && CheckRef(ref) == nil {
			// The ref may be gone (gitlab deletes it 14 days after close); the SHA fetch still runs.
			if m.fetch(ctx, false, fmt.Sprintf("+%s:refs/ci/pr/%d", ref, pull.Number)) == nil && have() {
				return nil
			}
		}
	}
	err := m.fetch(ctx, false, sha)
	if err == nil && have() {
		return nil
	}
	if err == nil {
		err = errors.New("the fetch did not bring it")
	}
	return fmt.Errorf("repository %s has no commit %s: %w", m.remote.Path, sha, err)
}

// LsRemote lists the host's branches and tags, or only ref when it is not "", by full name. A tag
// shows its raw target, which is a tag object for an annotated tag (KTD9). Entries that are not a
// valid ref with a full SHA are left out.
func (m *Mirror) LsRemote(ctx context.Context, ref string) (map[string]string, error) {
	args := []string{"ls-remote", "--heads", "--tags", "--end-of-options", m.remote.URL}
	if ref != "" {
		if err := CheckRef(ref); err != nil {
			return nil, err
		}
		args = []string{"ls-remote", "--end-of-options", m.remote.URL, ref}
	}
	if err := os.MkdirAll(m.ms.Dir, 0o750); err != nil {
		return nil, err
	}
	out, err := m.ms.run(ctx, "", m.remote, nil, args...)
	if err != nil {
		return nil, err
	}
	refs := map[string]string{}
	for line := range strings.Lines(string(out)) {
		sha, name, _ := strings.Cut(strings.TrimSpace(line), "\t")
		if ValidSHA(sha) && CheckRef(name) == nil && (ref == "" || name == ref) {
			refs[name] = sha
		}
	}
	return refs, nil
}

// HasCommit reports whether the mirror holds commit sha.
func (m *Mirror) HasCommit(ctx context.Context, sha string) (bool, error) {
	if !ValidSHA(sha) {
		return false, fmt.Errorf("invalid commit SHA %q", sha)
	}
	if !m.exists() {
		return false, nil
	}
	_, err := m.git(ctx, nil, "cat-file", "-e", "--end-of-options", sha+"^{commit}")
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return false, nil
	}
	return err == nil, err
}

// RevParse returns the commit that rev, a full ref or a SHA, names in the mirror. Tags are peeled
// to their commit.
func (m *Mirror) RevParse(ctx context.Context, rev string) (string, error) {
	if !ValidSHA(rev) {
		if err := CheckRef(rev); err != nil {
			return "", err
		}
	}
	out, err := m.git(ctx, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", fmt.Errorf("repository %s has no commit %s", m.remote.Path, rev)
	}
	return strings.TrimSpace(string(out)), err
}

// YAMLFiles lists the .yml and .yaml files of commit sha by path, at most limit of them.
func (m *Mirror) YAMLFiles(ctx context.Context, sha string, limit int) ([]string, error) {
	if !ValidSHA(sha) {
		return nil, fmt.Errorf("invalid commit SHA %q", sha)
	}
	out, err := m.git(ctx, nil, "ls-tree", "-r", "-z", "--name-only", sha)
	if err != nil {
		return nil, err
	}
	files := []string{}
	for _, name := range strings.Split(string(out), "\x00") {
		if lower := strings.ToLower(name); (strings.HasSuffix(lower, ".yml") || strings.HasSuffix(lower, ".yaml")) && len(files) < limit {
			files = append(files, name)
		}
	}
	return files, nil
}

// ReadFile returns file path at commit sha. A path that does not exist there is an error that
// errors.Is fs.ErrNotExist; a commit the mirror lacks is a different error. A file over the YAML
// parser's limit (ytree.MaxBytes) is refused before it is read.
func (m *Mirror) ReadFile(ctx context.Context, sha, path string) ([]byte, error) {
	if !ValidSHA(sha) {
		return nil, fmt.Errorf("invalid commit SHA %q", sha)
	}
	if path == "" || strings.ContainsAny(path, "\n\r\x00") {
		return nil, fmt.Errorf("invalid file path %q", path)
	}
	// --batch-check takes the name on stdin, so no argument carries the untrusted path.
	out, err := m.git(ctx, strings.NewReader(sha+":"+path+"\n"), "cat-file", "--batch-check")
	if err != nil {
		return nil, err
	}
	header := bytes.TrimSuffix(out, []byte("\n"))
	if bytes.HasSuffix(header, []byte(" missing")) {
		if ok, err := m.HasCommit(ctx, sha); err != nil || !ok {
			return nil, fmt.Errorf("repository %s has no commit %s", m.remote.Path, sha)
		}
		return nil, fmt.Errorf("%s at %s: %w", path, sha, fs.ErrNotExist)
	}
	fields := strings.Fields(string(header))
	if len(fields) != 3 || !ValidSHA(fields[0]) {
		return nil, fmt.Errorf("git cat-file: unexpected answer %q", header)
	}
	size, err := strconv.Atoi(fields[2])
	if err != nil {
		return nil, fmt.Errorf("git cat-file: unexpected answer %q", header)
	}
	if fields[1] != "blob" {
		return nil, fmt.Errorf("%s at %s is not a file", path, sha)
	}
	if size > ytree.MaxBytes {
		return nil, fmt.Errorf("%s at %s is %d bytes, over the %d MB limit", path, sha, size, ytree.MaxBytes>>20)
	}
	body, err := m.git(ctx, nil, "cat-file", "blob", fields[0])
	if err != nil {
		return nil, err
	}
	return body, nil
}

// ChangedPaths lists the files that differ between commits from and to, renames as two paths.
func (m *Mirror) ChangedPaths(ctx context.Context, from, to string) ([]string, error) {
	if !ValidSHA(from) || !ValidSHA(to) {
		return nil, fmt.Errorf("invalid commit SHA %q or %q", from, to)
	}
	out, err := m.git(ctx, nil, "diff", "--name-only", "-z", "--no-renames", "--end-of-options", from, to, "--")
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 }), nil
}

// MergeBase returns the best common ancestor of commits a and b, or "" when they share none.
func (m *Mirror) MergeBase(ctx context.Context, a, b string) (string, error) {
	if !ValidSHA(a) || !ValidSHA(b) {
		return "", fmt.Errorf("invalid commit SHA %q or %q", a, b)
	}
	out, err := m.git(ctx, nil, "merge-base", "--end-of-options", a, b)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	return strings.TrimSpace(string(out)), err
}

var (
	// ErrMoved is a branch that moved on the host past the commit an edit started from.
	ErrMoved = errors.New("the branch moved on the host")
	// ErrUnchanged is an edit that leaves the file as it is.
	ErrUnchanged = errors.New("the file is unchanged")
)

// Author is who a commit the server makes is by; it is also the committer.
type Author struct{ Name, Email string }

// CommitFile writes content to path on branch as one commit on top of base, as CommitFiles does.
func (m *Mirror) CommitFile(ctx context.Context, branch, base, path string, content []byte, message string, author Author) (string, error) {
	return m.CommitFiles(ctx, branch, base, map[string][]byte{path: content}, message, author)
}

// CommitFiles writes each file of files (a nil content deletes the path) to branch as one commit on
// top of base, and pushes it with the remote's credentials. The push is a fast-forward, so a branch
// that moved past base is ErrMoved and the host keeps its commits. A host that refuses the push, for
// a protected branch or a token without write access, is an error with the host's reason. It
// returns the new commit; a change that leaves the tree as it is, is ErrUnchanged.
func (m *Mirror) CommitFiles(ctx context.Context, branch, base string, files map[string][]byte, message string, author Author) (string, error) {
	ref := "refs/heads/" + branch
	if err := CheckRef(ref); err != nil {
		return "", err
	}
	if !ValidSHA(base) {
		return "", fmt.Errorf("invalid commit SHA %q", base)
	}
	for path := range files {
		if path == "" || strings.ContainsAny(path, "\t\n\r\x00") {
			return "", fmt.Errorf("invalid file path %q", path)
		}
	}
	m.lock.Lock()
	defer m.lock.Unlock()
	if err := m.create(ctx); err != nil {
		return "", err
	}
	if err := m.fetch(ctx, false, "+"+ref+":"+ref); err != nil {
		return "", err
	}
	if head, err := m.RevParse(ctx, ref); err != nil {
		return "", err
	} else if head != base {
		return "", ErrMoved
	}
	baseTree, err := m.git(ctx, nil, "rev-parse", "--verify", "--end-of-options", base+"^{tree}")
	if err != nil {
		return "", err
	}
	// --index-info takes each path on stdin, so no argument carries one; mode 0 removes the path.
	var info strings.Builder
	for _, path := range slices.Sorted(maps.Keys(files)) {
		content := files[path]
		if content == nil {
			fmt.Fprintf(&info, "0 %s\t%s\n", strings.Repeat("0", 40), path)
			continue
		}
		blob, err := m.git(ctx, bytes.NewReader(content), "hash-object", "-w", "--stdin")
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&info, "100644 %s\t%s\n", bytes.TrimSpace(blob), path)
	}
	// A private index builds the new tree in the bare mirror; nothing else reads it.
	index := filepath.Join(m.Path, "ci-edit-"+strconv.FormatInt(time.Now().UnixNano(), 36)+".index")
	defer os.Remove(index)
	ix := func(stdin io.Reader, args ...string) ([]byte, error) {
		return m.ms.runEnv(ctx, m.Path, Remote{}, []string{"GIT_INDEX_FILE=" + index}, stdin, args...)
	}
	if _, err := ix(nil, "read-tree", "--end-of-options", base); err != nil {
		return "", err
	}
	if _, err := ix(strings.NewReader(info.String()), "update-index", "--index-info"); err != nil {
		return "", err
	}
	tree, err := ix(nil, "write-tree")
	if err != nil {
		return "", err
	}
	if bytes.Equal(bytes.TrimSpace(tree), bytes.TrimSpace(baseTree)) {
		return "", ErrUnchanged
	}
	who := []string{"GIT_AUTHOR_NAME=" + author.Name, "GIT_AUTHOR_EMAIL=" + author.Email,
		"GIT_COMMITTER_NAME=" + author.Name, "GIT_COMMITTER_EMAIL=" + author.Email}
	out, err := m.ms.runEnv(ctx, m.Path, Remote{}, who, strings.NewReader(message), "commit-tree", strings.TrimSpace(string(tree)), "-p", base, "-F", "-")
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(string(out))
	if _, err := m.ms.run(ctx, m.Path, m.remote, nil, "push", "--quiet", "--end-of-options", m.remote.URL, commit+":"+ref); err != nil {
		if s := err.Error(); strings.Contains(s, "non-fast-forward") || strings.Contains(s, "fetch first") {
			return "", ErrMoved
		}
		return "", err
	}
	if _, err := m.git(ctx, nil, "update-ref", "--end-of-options", ref, commit, base); err != nil {
		return "", err
	}
	return commit, nil
}

// Commit is what a run shows of the commit it builds.
type Commit struct {
	// Subject is the first line of the message and Body the rest, without the blank line between.
	Subject, Body           string
	AuthorName, AuthorEmail string
	// Parent is the first parent's SHA; "": a root commit.
	Parent string
}

// Commit reads commit sha.
func (m *Mirror) Commit(ctx context.Context, sha string) (Commit, error) {
	if !ValidSHA(sha) {
		return Commit{}, fmt.Errorf("invalid commit SHA %q", sha)
	}
	out, err := m.git(ctx, nil, "log", "-1", "--format=%an%x00%ae%x00%P%x00%B", "--end-of-options", sha, "--")
	if err != nil {
		return Commit{}, err
	}
	parts := strings.SplitN(string(out), "\x00", 4)
	if len(parts) != 4 {
		return Commit{}, fmt.Errorf("git log: unexpected answer for %s", sha)
	}
	subject, body, _ := strings.Cut(parts[3], "\n")
	parent, _, _ := strings.Cut(parts[2], " ")
	return Commit{Subject: subject, Body: strings.TrimSpace(body), AuthorName: parts[0], AuthorEmail: parts[1], Parent: parent}, nil
}

// Branches returns the mirror's branches and their commits, by full name.
func (m *Mirror) Branches(ctx context.Context) (map[string]string, error) {
	out, err := m.git(ctx, nil, "for-each-ref", "--format=%(objectname) %(refname)", "--end-of-options", "refs/heads/")
	if err != nil {
		return nil, err
	}
	branches := map[string]string{}
	for line := range strings.Lines(string(out)) {
		sha, name, _ := strings.Cut(strings.TrimSpace(line), " ")
		branches[name] = sha
	}
	return branches, nil
}

func (m *Mirror) exists() bool {
	_, err := os.Stat(filepath.Join(m.Path, "HEAD"))
	return err == nil
}

// create makes the bare mirror with gc.auto=0, so git never deletes a pinned commit's objects. It
// builds it beside its place and renames it, so a crash never leaves a mirror without that setting.
// shortcut: mirrors are never garbage collected and grow without bound, add a collection that
// keeps every commit a run pinned when disk use demands it (TD-41).
func (m *Mirror) create(ctx context.Context) error {
	if m.exists() {
		return nil
	}
	tmp := m.Path + ".tmp"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := os.MkdirAll(m.ms.Dir, 0o750); err != nil {
		return err
	}
	if _, err := m.ms.run(ctx, "", Remote{}, nil, "init", "--quiet", "--bare", "--", tmp); err != nil {
		return err
	}
	if _, err := m.ms.run(ctx, tmp, Remote{}, nil, "config", "gc.auto", "0"); err != nil {
		return err
	}
	return os.Rename(tmp, m.Path)
}

// fetch fetches refspecs from the remote, under the caller's lock.
func (m *Mirror) fetch(ctx context.Context, prune bool, refspecs ...string) error {
	args := []string{"fetch", "--quiet"}
	if prune {
		args = append(args, "--prune")
	}
	_, err := m.ms.run(ctx, m.Path, m.remote, nil, append(append(args, "--end-of-options", m.remote.URL), refspecs...)...)
	return err
}

// git runs a local git command in the mirror. It carries no credential, except in a partial clone,
// where a read may fetch a missing file from the host.
func (m *Mirror) git(ctx context.Context, stdin io.Reader, args ...string) ([]byte, error) {
	var r Remote
	if m.lazy {
		r = m.remote
	}
	return m.ms.run(ctx, m.Path, r, stdin, args...)
}

// run runs git in repository gitDir ("" for none) and returns its stdout. r is the remote the
// command talks to, or Remote{} for a local command. Credentials reach git only through the
// environment (KTD6): r's header goes in as an extraHeader through GIT_CONFIG_COUNT, never in an
// argument or a URL, and no host configuration, credential helper or prompt takes part. The error
// carries git's stderr without URL user info.
func (ms *Mirrors) run(ctx context.Context, gitDir string, r Remote, stdin io.Reader, args ...string) ([]byte, error) {
	return ms.runEnv(ctx, gitDir, r, nil, stdin, args...)
}

// runEnv is run with extra environment variables, such as a commit's author.
func (ms *Mirrors) runEnv(ctx context.Context, gitDir string, r Remote, extra []string, stdin io.Reader, args ...string) ([]byte, error) {
	timeout := ms.Timeout
	if timeout == 0 {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	name := ms.Git
	if name == "" {
		name = "git"
	}
	env, err := ms.env(ctx, r)
	if err != nil {
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	cmd.Dir = ms.Dir
	if gitDir != "" {
		cmd.Dir = gitDir
		cmd.Env = append(cmd.Env, "GIT_DIR="+gitDir)
	}
	cmd.Env = append(cmd.Env, extra...)
	// A killed git can leave git-remote-https holding the output pipes.
	cmd.WaitDelay = 5 * time.Second
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("%w: %w", err, ctx.Err())
		}
		if msg := scrub(strings.TrimSpace(stderr.String())); msg != "" {
			return stdout.Bytes(), fmt.Errorf("git %s: %w: %s", args[0], err, msg)
		}
		return stdout.Bytes(), fmt.Errorf("git %s: %w", args[0], err)
	}
	return stdout.Bytes(), nil
}

// env is the process environment without git's own variables, plus the fixed settings of KTD6.
// git follows no redirect and speaks only https, so a host cannot send it, or r's credential, to
// another address. r's host must pass the server's outbound guard (safedial), and git is held to
// the addresses that passed it.
func (ms *Mirrors) env(ctx context.Context, r Remote) ([]string, error) {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") && !strings.HasPrefix(kv, "SSH_ASKPASS=") {
			env = append(env, kv)
		}
	}
	config := [][2]string{{"credential.helper", ""}, {"protocol.version", "2"}, {"http.followRedirects", "false"},
		{"protocol.allow", "never"}, {"protocol.https.allow", "always"}}
	if r.URL != "" {
		u, err := url.Parse(r.URL)
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("invalid remote URL")
		}
		pin, err := pinHost(ctx, u)
		if err != nil {
			return nil, err
		}
		if pin != "" {
			config = append(config, [2]string{"http.curloptResolve", pin})
		}
		if r.header != "" {
			// Scoped to the remote's own origin, never a global header.
			config = append(config, [2]string{"http." + u.Scheme + "://" + u.Host + "/.extraHeader", r.header})
		}
	}
	if ms.CAFile != "" {
		config = append(config, [2]string{"http.sslCAInfo", ms.CAFile})
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_COUNT="+strconv.Itoa(len(config)))
	for i, kv := range config {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, kv[1]))
	}
	return env, nil
}

var lookupNetIP = net.DefaultResolver.LookupNetIP // a test answers for a name of its own

// pinHost refuses u's host when none of its addresses passes safedial, the rule every other
// outbound request of the server follows (private ranges pass, loopback and link-local do not). It
// returns a curl resolve entry, host:port:addr[,addr], that holds git to the checked addresses, so
// a second lookup by git cannot answer differently; "" when no pin is needed. Through a proxy the
// proxy resolves the host, as for the server's guarded HTTP clients, so nothing is checked here.
func pinHost(ctx context.Context, u *url.URL) (string, error) {
	if p, err := http.ProxyFromEnvironment(&http.Request{URL: u}); err != nil || p != nil {
		return "", err
	}
	host, port := u.Hostname(), u.Port()
	if port == "" {
		port = "443"
	}
	allowed := func(ip netip.Addr) bool {
		return safedial.Control("tcp", net.JoinHostPort(ip.Unmap().String(), port), nil) == nil
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !allowed(ip) {
			return "", fmt.Errorf("the git host %s is an address the server does not connect to", host)
		}
		return "", nil
	}
	ips, err := lookupNetIP(ctx, "ip", host)
	if err != nil {
		return "", fmt.Errorf("cannot resolve the git host %s: %w", host, err)
	}
	var addrs []string
	for _, ip := range ips {
		if ip = ip.Unmap(); allowed(ip) {
			if ip.Is6() {
				addrs = append(addrs, "["+ip.String()+"]")
			} else {
				addrs = append(addrs, ip.String())
			}
		}
	}
	if len(addrs) == 0 {
		return "", fmt.Errorf("the git host %s resolves only to addresses the server does not connect to", host)
	}
	return host + ":" + port + ":" + strings.Join(addrs, ","), nil
}

var urlUserInfo = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/\s@]*@`)

// scrub removes user info from the URLs in git's messages.
func scrub(s string) string { return urlUserInfo.ReplaceAllString(s, "$1") }

// ValidSHA reports whether s is a full commit SHA: 40 lowercase hex characters (KTD6).
func ValidSHA(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range []byte(s) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// CheckRef refuses a ref that git must not receive (KTD6): it must be a full name under refs/,
// pass git's ref-name rules (git check-ref-format) and have no component starting with "-".
func CheckRef(ref string) error {
	bad := !strings.HasPrefix(ref, "refs/") || strings.HasSuffix(ref, ".") ||
		strings.Contains(ref, "..") || strings.Contains(ref, "@{") || strings.ContainsAny(ref, " ~^:?*[\\\x7f")
	for _, part := range strings.Split(ref, "/") {
		bad = bad || part == "" || part[0] == '.' || part[0] == '-' || strings.HasSuffix(part, ".lock")
	}
	for _, c := range []byte(ref) {
		bad = bad || c < ' '
	}
	if bad {
		return fmt.Errorf("invalid ref %q", ref)
	}
	return nil
}

// CheckRepoPath refuses a repository path that could leave its connection's repositories (KTD6):
// an empty path, one starting with "/", or one containing "..", a backslash, "@", "?", "#", "%"
// or a scheme. "%" is refused too, because an escaped ".." would pass the other checks.
func CheckRepoPath(p string) error {
	if p == "" || p[0] == '/' || strings.Contains(p, "..") || strings.ContainsAny(p, `\@?#%`) || strings.Contains(p, "://") {
		return fmt.Errorf("invalid repository path %q", p)
	}
	return nil
}
