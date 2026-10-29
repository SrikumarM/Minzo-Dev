// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
)

// gitHost is the API of the git host behind a git connection, for the tasks that call it
// (PullRequestComment@1, GitReleaseManage@1, ReleaseAssetDownload@1; ADR 0028, T3-4). The job
// receives such a connection only when it neither polls nor reports status (docs/git-hosts.md
// section 7.1), so its token cannot forge a status.
type gitHost struct {
	kind string   // github, gitlab or ms-git-repos
	base *url.URL // the API base: api.github.com, <host>/api/v3, <host>/api/v4, or the organization
	repo string   // the repository path, as the API names it
	auth string   // the Authorization or Private-Token value
	name string   // the connection's name
	s    *stepRun
}

// gitHostClient makes the git host calls. It follows redirects and drops the credentials when one
// changes the scheme or leaves the host, as an asset download does to the host's storage: Go
// itself keeps a custom header such as Private-Token, and keeps every header from https to http.
var gitHostClient = &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if req.URL.Scheme != via[0].URL.Scheme || !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
		req.Header.Del("Authorization")
		req.Header.Del("Private-Token")
	}
	return nil
}}

// newGitHost returns the API of repository repo on the git connection that input names. A
// generic-git connection has no API, so it fails the step.
func newGitHost(s *stepRun, input, repo string) (*gitHost, error) {
	name := s.inputs[input]
	if name == "" {
		return nil, fmt.Errorf("the input %s is required", input)
	}
	c, ok := s.j.msg.Connections[name]
	if !ok {
		return nil, fmt.Errorf("input '%s': this job did not receive git connection '%s' (a run from a fork receives no connections)", input, name)
	}
	repo = strings.TrimSuffix(strings.Trim(repo, "/"), ".git")
	if repo == "" {
		return nil, errors.New("the repository is empty: set the repository input")
	}
	base, err := url.Parse(strings.TrimSuffix(c.URL, "/"))
	if err != nil || base.Host == "" {
		return nil, fmt.Errorf("connection '%s' has no valid URL", name)
	}
	h := &gitHost{kind: c.Kind, repo: repo, name: name, s: s}
	switch c.Kind {
	case "github":
		h.base, h.auth = base.JoinPath("api/v3"), "Bearer "+c.Auth.Token
		if strings.EqualFold(base.Host, "github.com") {
			h.base = &url.URL{Scheme: "https", Host: "api.github.com"}
		}
	case "gitlab":
		h.base, h.auth = base.JoinPath("api/v4"), c.Auth.Token
	case "ms-git-repos":
		h.base, h.auth = base, "Basic "+base64.StdEncoding.EncodeToString([]byte(":"+c.Auth.Token))
	default:
		return nil, fmt.Errorf("connection '%s' is a %s connection, which has no host API; use a github, gitlab or ms-git-repos connection", name, c.Kind)
	}
	return h, nil
}

// newReleaseHost is newGitHost for the release tasks: a ms-git-repos host has no releases.
func newReleaseHost(s *stepRun, input, repo string) (*gitHost, error) {
	h, err := newGitHost(s, input, repo)
	if err == nil && h.kind == "ms-git-repos" {
		return nil, errors.New("a ms-git-repos connection has no releases")
	}
	return h, err
}

// project is the repository as the gitlab API names it: one escaped path segment.
func (h *gitHost) project() string { return "projects/" + url.PathEscape(h.repo) }

// root is the API path of the repository: repos/<owner>/<repo> on github, projects/<id> on
// gitlab.
func (h *gitHost) root() string {
	if h.kind == "github" {
		return "repos/" + h.repo
	}
	return h.project()
}

// trusted reports whether u may get the connection's credentials: it has the API base's scheme
// and host (or is github.com's upload host) and, on gitlab, names the repository's project under
// the API or its web pages, so a release link to another project of the host gets none.
func (h *gitHost) trusted(u *url.URL) bool {
	if h.kind == "github" && h.base.Host == "api.github.com" && u.Scheme == "https" && u.Host == "uploads.github.com" {
		return true
	}
	if u.Scheme != h.base.Scheme || !strings.EqualFold(u.Host, h.base.Host) {
		return false
	}
	if h.kind != "gitlab" {
		return true
	}
	if slices.Contains(strings.Split(u.Path, "/"), "..") {
		return false
	}
	api := "/" + strings.Trim(h.base.EscapedPath(), "/")
	p := strings.ToLower(u.EscapedPath())
	return strings.HasPrefix(p, strings.ToLower(api+"/"+h.project()+"/")) ||
		strings.HasPrefix(p, strings.ToLower(strings.TrimSuffix(api, "/api/v4")+"/"+h.repo+"/-/"))
}

// denied words a host answer that the repository or what does not exist (404), or that the
// connection may not do may on it (401, 403), for the task; other errors stay as they are.
func (h *gitHost) denied(err error, what, may string) error {
	switch {
	case isHostCode(err, http.StatusNotFound):
		return fmt.Errorf("the repository %s or %s does not exist, or the connection cannot see it: %w", h.repo, what, err)
	case isHostCode(err, http.StatusUnauthorized), isHostCode(err, http.StatusForbidden):
		return fmt.Errorf("connection '%s' may not %s %s: %w", h.name, may, h.repo, err)
	}
	return err
}

// hostError is a host answer other than 2xx.
type hostError struct {
	Code int
	msg  string
}

func (e *hostError) Error() string { return e.msg }

// isHostCode reports whether err is a host answer with code.
func isHostCode(err error, code int) bool {
	var e *hostError
	return errors.As(err, &e) && e.Code == code
}

// call sends method to path under the API base (a full URL when it has a scheme) with body, when
// not nil, as JSON, and decodes a JSON answer into out when out is not nil. An answer other than
// 2xx is a *hostError naming the start of its body.
func (h *gitHost) call(ctx context.Context, method, path string, body any, out any) error {
	resp, err := h.send(ctx, method, path, body, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(out); err != nil {
		return fmt.Errorf("%s %s: read the answer: %w", method, redactURL(resp.Request.URL.String()), err)
	}
	return nil
}

// send is call without decoding, with the request headers header: the caller closes the 2xx
// answer's body. A body of type io.Reader goes as is.
func (h *gitHost) send(ctx context.Context, method, path string, body any, header map[string]string) (*http.Response, error) {
	u := path
	if !strings.Contains(path, "://") {
		u = h.base.String() + "/" + strings.TrimPrefix(path, "/")
	}
	var r io.Reader
	contentType := ""
	switch b := body.(type) {
	case nil:
	case io.Reader:
		r = b
	default:
		j, err := json.Marshal(b)
		if err != nil {
			return nil, err
		}
		r, contentType = bytes.NewReader(j), "application/json"
	}
	req, err := http.NewRequestWithContext(ctx, method, u, r)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	// NewRequest sizes in-memory bodies only; an upload host may refuse a chunked file, and Go
	// sends a body of length 0 chunked too.
	if f, ok := r.(*os.File); ok {
		if fi, err := f.Stat(); err == nil {
			if req.ContentLength = fi.Size(); req.ContentLength == 0 {
				req.Body = http.NoBody
			}
		}
	}
	if h.trusted(req.URL) {
		h.authorize(req)
	}
	resp, err := gitHostClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, redactURL(req.URL.String()), errors.Unwrap(err))
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, &hostError{resp.StatusCode, fmt.Sprintf("%s %s answered %s: %s", method, redactURL(req.URL.String()), resp.Status,
			h.s.m.Mask(strings.TrimSpace(string(msg))))}
	}
	return resp, nil
}

// getPages calls GET path one page of 100 items at a time and passes each item to each, until
// each returns false or a page is short.
func getPages[T any](ctx context.Context, h *gitHost, path string, each func(T) bool) error {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	for page := 1; ; page++ {
		var items []T
		if err := h.call(ctx, http.MethodGet, fmt.Sprintf("%s%sper_page=100&page=%d", path, sep, page), nil, &items); err != nil {
			return err
		}
		for _, it := range items {
			if !each(it) {
				return nil
			}
		}
		if len(items) < 100 {
			return nil
		}
	}
}

// release is a release as github or gitlab answers it.
type release struct {
	ID         int64           `json:"id"`
	Name       string          `json:"name"`
	Tag        string          `json:"tag_name"`
	Draft      bool            `json:"draft"`
	Prerelease bool            `json:"prerelease"`
	UploadURL  string          `json:"upload_url"`
	Assets     json.RawMessage `json:"assets"` // github: a list; gitlab: {links: [...]}
}

// releaseAsset is a github release asset, url its API URL, or a gitlab release link.
type releaseAsset struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

// files are the assets of r on a host of kind: on github its uploaded files, on gitlab its
// links. gitlab's source archives are not assets.
func (r *release) files(kind string) ([]releaseAsset, error) {
	if len(r.Assets) == 0 {
		return nil, nil
	}
	var list []releaseAsset
	var err error
	if kind == "github" {
		err = json.Unmarshal(r.Assets, &list)
	} else {
		var g struct {
			Links []releaseAsset `json:"links"`
		}
		err = json.Unmarshal(r.Assets, &g)
		list = g.Links
	}
	if err != nil {
		return nil, fmt.Errorf("read the release assets: %w", err)
	}
	return list, nil
}

// authorize adds the connection's credentials and the API headers of the kind to req.
func (h *gitHost) authorize(req *http.Request) {
	switch h.kind {
	case "github":
		req.Header.Set("Authorization", h.auth)
		req.Header.Set("X-Github-Api-Version", "2022-11-28")
		if req.Header.Get("Accept") == "" {
			req.Header.Set("Accept", "application/vnd.github+json")
		}
	case "gitlab":
		req.Header.Set("Private-Token", h.auth)
	default:
		req.Header.Set("Authorization", h.auth)
	}
}
