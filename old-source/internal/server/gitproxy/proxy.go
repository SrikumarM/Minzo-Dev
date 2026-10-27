// SPDX-License-Identifier: Apache-2.0

// Package gitproxy serves the git smart-HTTP proxy agents fetch their run's pinned commits from
// (ADR 0002, ADR 0014, KTD16). It denies by default: only a running dispatch's job token, only
// protocol v2 upload-pack, and only fetch requests whose every line is on a fixed list and whose
// every want is the commit the run pinned for the alias. The checked request goes to
// git http-backend over the replica's mirror.
package gitproxy

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cgi"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
)

// Pattern is the ServeMux pattern the proxy is mounted on; it reads the three path values.
// ServeMux cannot match {alias}.git, so {repo} carries the suffix (KTD16).
const Pattern = protocol.BasePath + "/git/{dispatchId}/{repo}/{rest...}"

// maxBody caps a request body after gzip inflation (KTD16).
const maxBody = 10 << 20

// Proxy is the git proxy of one replica. It is an http.Handler for Pattern.
type Proxy struct {
	db      store.DB
	mirrors *gitprovider.Mirrors
	sealer  *secrets.Sealer
	log     *slog.Logger
	backend *cgi.Handler
}

// New returns the proxy over mirrors. It finds git http-backend in the exec path of the git binary
// the mirrors use.
func New(db store.DB, mirrors *gitprovider.Mirrors, sealer *secrets.Sealer, log *slog.Logger) (*Proxy, error) {
	git := mirrors.Git
	if git == "" {
		git = "git"
	}
	out, err := exec.Command(git, "--exec-path").Output()
	if err != nil {
		return nil, fmt.Errorf("git proxy: git --exec-path: %w", err)
	}
	return &Proxy{db: db, mirrors: mirrors, sealer: sealer, log: log, backend: &cgi.Handler{
		Path: filepath.Join(strings.TrimSpace(string(out)), "git-http-backend"),
		Env: []string{"GIT_PROJECT_ROOT=" + mirrors.Dir, "GIT_HTTP_EXPORT_ALL=1", "GIT_PROTOCOL=version=2",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_COUNT=3",
			"GIT_CONFIG_KEY_0=http.getanyfile", "GIT_CONFIG_VALUE_0=false",
			"GIT_CONFIG_KEY_1=http.receivepack", "GIT_CONFIG_VALUE_1=false",
			"GIT_CONFIG_KEY_2=http.uploadarchive", "GIT_CONFIG_VALUE_2=false"},
	}}, nil
}

// refusal is an answer other than the git exchange, sent as protocol.ErrorBody.
type refusal struct {
	status    int
	code, msg string
}

func (e *refusal) Error() string { return e.code + ": " + e.msg }

func badRequest(format string, args ...any) error {
	return &refusal{http.StatusBadRequest, "bad_request", fmt.Sprintf(format, args...)}
}

var (
	errToken = &refusal{http.StatusUnauthorized, protocol.CodeJobTokenInvalid,
		"the job token is not valid for a running dispatch of a run"}
	errPush  = &refusal{http.StatusForbidden, "forbidden", "the git proxy serves fetches only"}
	errRoute = &refusal{http.StatusNotFound, "not_found",
		"the git proxy serves only GET info/refs?service=git-upload-pack and POST git-upload-pack"}
)

// ServeHTTP serves one request routed by Pattern.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	err := p.serve(w, r)
	if err == nil {
		return
	}
	var e *refusal
	if !errors.As(err, &e) {
		p.log.Error("git proxy request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		e = &refusal{http.StatusInternalServerError, "internal", "internal error; the server log has the details"}
	}
	var body protocol.ErrorBody
	body.Error.Code, body.Error.Message = e.code, e.msg
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(e.status)
	json.NewEncoder(w).Encode(body) //nolint:errcheck // the client went away
}

func (p *Proxy) serve(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	d, err := p.dispatch(r)
	if err != nil {
		return err
	}
	rest := r.PathValue("rest")
	get := r.Method == http.MethodGet && rest == "info/refs" && r.URL.RawQuery == "service=git-upload-pack"
	post := r.Method == http.MethodPost && rest == "git-upload-pack"
	switch {
	case rest == "git-receive-pack" || r.URL.Query().Get("service") == "git-receive-pack":
		return errPush
	case !get && !post:
		return errRoute
	case r.Header.Get("Git-Protocol") != "version=2":
		return badRequest("the git proxy needs git protocol version 2 (the Git-Protocol: version=2 header)")
	}

	run, err := store.RunByID(ctx, p.db, *d.RunID)
	if err != nil {
		return err
	}
	alias, isGit := strings.CutSuffix(r.PathValue("repo"), ".git")
	var resources map[string]struct {
		Repository int64  `json:"repository"`
		SHA        string `json:"sha"`
	}
	if err := json.Unmarshal(run.Resources, &resources); err != nil {
		return fmt.Errorf("run %d resources: %w", run.ID, err)
	}
	pin, ok := resources[alias]
	if !isGit || !ok || pin.Repository == 0 {
		return &refusal{http.StatusNotFound, "not_found", fmt.Sprintf("the run pinned no repository %q", alias)}
	}

	var body []byte
	if post {
		req, err := readRequest(r)
		if err != nil {
			return err
		}
		if req.command == "ls-refs" {
			// No branch or tag name leaves the server.
			w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
			w.Header().Set("Cache-Control", "no-cache")
			io.WriteString(w, flushPkt) //nolint:errcheck // the client went away
			return nil
		}
		if body, err = fetchBody(req, pin.SHA); err != nil {
			return err
		}
	}

	m, err := p.mirror(ctx, pin.Repository, alias, run, pin.SHA)
	if err != nil {
		return err
	}
	cr := r.Clone(ctx)
	cr.URL = &url.URL{Path: "/" + filepath.Base(m.Path) + "/" + rest}
	if get {
		cr.URL.RawQuery = r.URL.RawQuery
	}
	cr.Body, cr.ContentLength, cr.TransferEncoding = io.NopCloser(bytes.NewReader(body)), int64(len(body)), nil
	for _, h := range []string{"Authorization", "Cookie", "Content-Encoding", "Content-Length"} {
		cr.Header.Del(h)
	}
	p.backend.ServeHTTP(w, cr)
	return nil
}

// dispatch returns the running dispatch the request's job token belongs to. It must be the
// dispatch of the path and belong to a run; anything else is errToken.
func (p *Proxy) dispatch(r *http.Request) (store.Dispatch, error) {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	id, err := strconv.ParseInt(r.PathValue("dispatchId"), 10, 64)
	if err != nil || !strings.EqualFold(scheme, "Bearer") || !strings.HasPrefix(token, auth.JobTokenPrefix) {
		return store.Dispatch{}, errToken
	}
	d, err := store.RunningDispatchByToken(r.Context(), p.db, auth.Hash(token))
	if errors.Is(err, store.ErrNotFound) || err == nil && (d.ID != id || d.RunID == nil) {
		return store.Dispatch{}, errToken
	}
	return d, err
}

// mirror returns the mirror of repository id holding commit sha, fetching what it lacks. The self
// repository of a pull request run fetches the pull request's head ref too (ADR 0014).
func (p *Proxy) mirror(ctx context.Context, id int64, alias string, run store.Run, sha string) (*gitprovider.Mirror, error) {
	m, repo, err := gitprovider.MirrorOf(ctx, p.db, p.mirrors, p.sealer, id)
	if err != nil {
		return nil, err
	}
	var pull *gitprovider.PullRequest
	if alias == "self" && run.PullRequest != nil {
		var pr struct {
			Number int    `json:"number"`
			Source string `json:"source"`
		}
		if err := json.Unmarshal(run.PullRequest, &pr); err != nil {
			return nil, fmt.Errorf("run %d pull request: %w", run.ID, err)
		}
		pull = &gitprovider.PullRequest{Number: pr.Number, Source: pr.Source}
	}
	if err := m.EnsureCommit(ctx, sha, pull); err != nil {
		p.log.Warn("git proxy: pinned commit unavailable", "repository", repo.Path, "sha", sha, "err", err)
		return nil, &refusal{http.StatusNotFound, "not_found",
			fmt.Sprintf("repository %s: commit %s is not available; the host no longer has it or could not be reached", repo.Path, sha)}
	}
	return m, nil
}

// request is a protocol v2 command request: command=<name>, capability lines, a delim packet,
// argument lines and a flush packet (gitprotocol-v2).
type request struct {
	command    string
	head, args []pkt // head is the command line and the capabilities
}

// readRequest reads the whole body, inflating gzip, caps it at maxBody and parses it. Only the
// ls-refs and fetch commands and the capabilities agent, object-format=sha1 and session-id pass.
func readRequest(r *http.Request) (request, error) {
	var in io.Reader = io.LimitReader(r.Body, maxBody+1)
	switch r.Header.Get("Content-Encoding") {
	case "":
	case "gzip":
		z, err := gzip.NewReader(in)
		if err != nil {
			return request{}, badRequest("the gzip body is invalid: %v", err)
		}
		in = z
	default:
		return request{}, badRequest("Content-Encoding must be gzip or absent")
	}
	b, err := io.ReadAll(io.LimitReader(in, maxBody+1))
	if err != nil {
		return request{}, badRequest("read the body: %v", err)
	}
	if len(b) > maxBody {
		return request{}, &refusal{http.StatusRequestEntityTooLarge, "too_large", "the request body is over 10 MiB"}
	}
	ps, err := readPkts(b)
	if err != nil {
		return request{}, badRequest("%v", err)
	}
	var req request
	i := 0
	for ; i < len(ps) && !ps[i].special; i++ {
		req.head = append(req.head, ps[i])
	}
	if i < len(ps) && ps[i].data == delimPkt {
		for i++; i < len(ps) && !ps[i].special; i++ {
			req.args = append(req.args, ps[i])
		}
	}
	if len(req.head) == 0 || i != len(ps)-1 || ps[i].data != flushPkt {
		return request{}, badRequest("the body must be one protocol v2 command request ending in a flush packet")
	}
	cmd, ok := strings.CutPrefix(line(req.head[0]), "command=")
	if !ok || cmd != "ls-refs" && cmd != "fetch" {
		return request{}, badRequest("the command line %q is not allowed", line(req.head[0]))
	}
	req.command = cmd
	for _, c := range req.head[1:] {
		l := line(c)
		if !strings.HasPrefix(l, "agent=") && !strings.HasPrefix(l, "session-id=") && l != "object-format=sha1" {
			return request{}, badRequest("the capability %q is not allowed", l)
		}
	}
	return req, nil
}

// fetchFlags are the fetch arguments that pass as they are (KTD16).
var fetchFlags = []string{"done", "thin-pack", "ofs-delta", "no-progress", "wait-for-done", "sideband-all"}

// depth is a finite deepen: a plain decimal from 1 to 99,999,999, far below git's infinite depth.
var depth = regexp.MustCompile(`^[1-9][0-9]{0,7}$`)

// fetchBody checks a fetch request and returns the body for git: every want must be sha, and
// every other argument on the fixed list. include-tag is dropped, because a tag is not a pinned
// commit.
func fetchBody(req request, sha string) ([]byte, error) {
	out := append(slices.Clip(req.head), pkt{data: delimPkt, special: true})
	wants := 0
	for _, a := range req.args {
		l := line(a)
		verb, arg, _ := strings.Cut(l, " ")
		switch {
		case l == "include-tag":
			continue
		case verb == "want" && gitprovider.ValidSHA(arg):
			if arg != sha {
				return nil, &refusal{http.StatusForbidden, "forbidden", fmt.Sprintf("commit %s is not pinned for this repository in the run", arg)}
			}
			wants++
		case (verb == "have" || verb == "shallow") && gitprovider.ValidSHA(arg):
		case verb == "deepen" && depth.MatchString(arg):
		case slices.Contains(fetchFlags, l):
		default:
			return nil, badRequest("the fetch argument %q is not allowed", l)
		}
		out = append(out, a)
	}
	if wants == 0 {
		return nil, badRequest("a fetch must want the pinned commit")
	}
	return writePkts(append(out, pkt{data: flushPkt, special: true})), nil
}

// line is the text of a data pkt-line without its optional trailing newline.
func line(p pkt) string { return strings.TrimSuffix(p.data, "\n") }
