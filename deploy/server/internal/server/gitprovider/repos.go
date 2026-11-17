// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Repo is one repository a host lists.
type Repo struct {
	// Path is the repository path under the connection URL, as a pipeline names it.
	Path          string
	DefaultBranch string // "" for an empty repository
	Description   string
}

// RepoPage is one page of ListRepositories.
type RepoPage struct {
	Items []Repo
	// Next is the cursor of the following page, or "" on the last one.
	Next string
}

const (
	// repoScanPages and repoScanPerPage bound a filtered read: 5 host pages of 100.
	repoScanPages   = 5
	repoScanPerPage = 100
	maxRepoLimit    = 100
)

// Listable reports whether the host of kind has a repository list API. generic-git has none.
func Listable(kind string) bool { return kind == GitHub || kind == GitLab || kind == MSGit }

// hostGet reads one page of a host API as get does for a pull request list: a call refused for
// the rate limit is a RateLimitError.
func hostGet(ctx context.Context, hc *http.Client, u string, h http.Header) (*http.Response, []byte, error) {
	var l PullList
	return l.get(ctx, hc, u, h)
}

// ListRepositories reads a page of the repositories the connection's token can see, on the
// github, gitlab or ms-git-repos connection at connURL. cursor is "" or a value an earlier page
// returned as Next; limit (1 to 100, default 25) is the page size. With a query it reads up to 5
// host pages from cursor, stops once limit repositories match, and keeps the repositories whose
// path or description contains query in any letter case, so a page may hold more than limit.
// shortcut: a filter scans at most 500 repositories per call because the hosts' search calls
// differ, page on with Next or add a host search call when a token sees thousands (TD-131).
func ListRepositories(ctx context.Context, hc *http.Client, kind, connURL string, auth Auth, query, cursor string, limit int) (RepoPage, error) {
	if !Listable(kind) {
		return RepoPage{}, fmt.Errorf("a %s connection has no repository list", kind)
	}
	base, err := CheckConnectionURL(connURL)
	if err != nil {
		return RepoPage{}, err
	}
	page := 1
	if cursor != "" {
		if page, err = strconv.Atoi(cursor); err != nil || page < 1 {
			return RepoPage{}, fmt.Errorf("invalid cursor %q", cursor)
		}
	}
	if limit < 1 {
		limit = 25
	}
	limit = min(limit, maxRepoLimit)
	perPage := limit
	if query != "" {
		perPage = repoScanPerPage
	}
	query = strings.ToLower(query)
	var out []Repo
	for scanned := 1; ; scanned++ {
		repos, more, err := listRepoPage(ctx, hc, kind, base, auth, page, perPage)
		if err != nil {
			return RepoPage{}, err
		}
		for _, r := range repos {
			if CheckRepoPath(r.Path) == nil && (query == "" ||
				strings.Contains(strings.ToLower(r.Path), query) || strings.Contains(strings.ToLower(r.Description), query)) {
				out = append(out, r)
			}
		}
		page++
		if !more {
			return RepoPage{Items: out}, nil
		}
		if query == "" || len(out) >= limit || scanned == repoScanPages {
			return RepoPage{Items: out, Next: strconv.Itoa(page)}, nil
		}
	}
}

// repoAllLimit bounds AllRepositories: 20 host pages of 100.
const repoAllLimit = 20 * repoScanPerPage

// AllRepositories reads every repository the connection's token can see, as ListRepositories does
// page by page, so a picker can group and filter them without paging. truncated says the token
// sees more than the first 2000.
// shortcut: stops at 2000 repositories (20 host calls), page with ListRepositories past that or
// add a host search call when a token sees more (TD-147).
func AllRepositories(ctx context.Context, hc *http.Client, kind, connURL string, auth Auth) (repos []Repo, truncated bool, err error) {
	if !Listable(kind) {
		return nil, false, fmt.Errorf("a %s connection has no repository list", kind)
	}
	base, err := CheckConnectionURL(connURL)
	if err != nil {
		return nil, false, err
	}
	perPage := repoScanPerPage
	if kind == MSGit {
		perPage = repoAllLimit // one answer holds the whole organization
	}
	for page := 1; ; page++ {
		rs, more, err := listRepoPage(ctx, hc, kind, base, auth, page, perPage)
		if err != nil {
			return nil, false, err
		}
		for _, r := range rs {
			if CheckRepoPath(r.Path) == nil {
				repos = append(repos, r)
			}
		}
		if !more {
			return repos, false, nil
		}
		if page*perPage >= repoAllLimit {
			return repos, true, nil
		}
	}
}

// listRepoPage reads host page number page of perPage repositories; more says another page follows.
func listRepoPage(ctx context.Context, hc *http.Client, kind string, base *url.URL, auth Auth, page, perPage int) (repos []Repo, more bool, err error) {
	switch kind {
	case GitHub:
		u := githubAPI(base).JoinPath("user/repos")
		u.RawQuery = fmt.Sprintf("sort=full_name&per_page=%d&page=%d", perPage, page)
		resp, body, err := hostGet(ctx, hc, u.String(), http.Header{
			"Accept":               {"application/vnd.github+json"},
			"X-Github-Api-Version": {"2022-11-28"},
			"Authorization":        {"Bearer " + auth.Token},
		})
		if err != nil {
			return nil, false, err
		}
		var rows []struct {
			FullName      string  `json:"full_name"`
			DefaultBranch string  `json:"default_branch"`
			Description   *string `json:"description"`
		}
		if err := json.Unmarshal(body, &rows); err != nil {
			return nil, false, fmt.Errorf("github repositories: %w", err)
		}
		for _, r := range rows {
			repos = append(repos, Repo{Path: r.FullName, DefaultBranch: r.DefaultBranch, Description: deref(r.Description)})
		}
		return repos, linkNext.MatchString(resp.Header.Get("Link")), nil
	case GitLab:
		u := base.JoinPath("api/v4/projects")
		u.RawQuery = fmt.Sprintf("membership=true&simple=true&order_by=path&sort=asc&per_page=%d&page=%d", perPage, page)
		resp, body, err := hostGet(ctx, hc, u.String(), http.Header{"Private-Token": {auth.Token}})
		if err != nil {
			return nil, false, err
		}
		var rows []struct {
			Path          string  `json:"path_with_namespace"`
			DefaultBranch string  `json:"default_branch"`
			Description   *string `json:"description"`
		}
		if err := json.Unmarshal(body, &rows); err != nil {
			return nil, false, fmt.Errorf("gitlab projects: %w", err)
		}
		for _, r := range rows {
			repos = append(repos, Repo{Path: r.Path, DefaultBranch: r.DefaultBranch, Description: deref(r.Description)})
		}
		return repos, resp.Header.Get("X-Next-Page") != "", nil
	default: // MSGit
		// The host lists every repository of the organization in one answer, so the pages are slices of it.
		u := base.JoinPath("_apis/git/repositories")
		u.RawQuery = "api-version=7.1"
		_, body, err := hostGet(ctx, hc, u.String(), http.Header{"Authorization": {basicAuth("", auth.Token)}})
		if err != nil {
			return nil, false, err
		}
		var rows struct {
			Value []struct {
				Name          string `json:"name"`
				DefaultBranch string `json:"defaultBranch"`
				IsDisabled    bool   `json:"isDisabled"`
				Project       struct {
					Name string `json:"name"`
				} `json:"project"`
			} `json:"value"`
		}
		if err := json.Unmarshal(body, &rows); err != nil {
			return nil, false, fmt.Errorf("ms-git-repos repositories: %w", err)
		}
		var all []Repo
		for _, r := range rows.Value {
			if !r.IsDisabled {
				all = append(all, Repo{Path: r.Project.Name + "/" + r.Name, DefaultBranch: strings.TrimPrefix(r.DefaultBranch, "refs/heads/")})
			}
		}
		from := min((page-1)*perPage, len(all))
		to := min(from+perPage, len(all))
		return all[from:to], to < len(all), nil
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Scratch returns Mirrors with this one's git settings that keep their folders under dir.
func (ms *Mirrors) Scratch(dir string) *Mirrors {
	return &Mirrors{Dir: dir, Git: ms.Git, Timeout: ms.Timeout, CAFile: ms.CAFile}
}

// FetchBranch fetches only the newest commit of branch, a name without refs/heads/, so a check of
// one file pulls neither every branch and tag nor the history.
func (m *Mirror) FetchBranch(ctx context.Context, branch string) error {
	ref := "refs/heads/" + branch
	if err := CheckRef(ref); err != nil {
		return err
	}
	m.lock.Lock()
	defer m.lock.Unlock()
	if err := m.create(ctx); err != nil {
		return err
	}
	_, err := m.ms.run(ctx, m.Path, m.remote.header, nil, "fetch", "--quiet", "--depth=1", "--end-of-options", m.remote.URL, "+"+ref+":"+ref)
	return err
}

// FetchBranchTree fetches the newest commit of branch with its folders but without file contents
// (a partial clone, blob:none). ReadFile then fetches only the files it reads, so a check of a large
// repository does not download every file. Use it only on a throwaway mirror: the missing contents
// would break a mirror that serves checkouts. A host without partial clone sends everything, as
// FetchBranch does.
func (m *Mirror) FetchBranchTree(ctx context.Context, branch string) error {
	ref := "refs/heads/" + branch
	if err := CheckRef(ref); err != nil {
		return err
	}
	m.lock.Lock()
	defer m.lock.Unlock()
	if err := m.create(ctx); err != nil {
		return err
	}
	// A named promisor remote lets git fetch a missing file on demand.
	for _, kv := range [][2]string{{"core.repositoryformatversion", "1"}, {"extensions.partialclone", "origin"},
		{"remote.origin.url", m.remote.URL}, {"remote.origin.promisor", "true"}, {"remote.origin.partialclonefilter", "blob:none"}} {
		if _, err := m.git(ctx, nil, "config", "--end-of-options", kv[0], kv[1]); err != nil {
			return err
		}
	}
	m.lazy = true
	_, err := m.ms.run(ctx, m.Path, m.remote.header, nil, "fetch", "--quiet", "--depth=1", "--filter=blob:none", "--end-of-options", "origin", "+"+ref+":"+ref)
	return err
}

// Heads lists the host's branches by short name, sorted, and the branch the host's HEAD names, or
// "" when it names none (an empty repository, or a host that does not say). It needs no mirror.
func (m *Mirror) Heads(ctx context.Context) (def string, branches []string, err error) {
	if err := os.MkdirAll(m.ms.Dir, 0o750); err != nil {
		return "", nil, err
	}
	out, err := m.ms.run(ctx, "", m.remote.header, nil, "ls-remote", "--symref", "--end-of-options", m.remote.URL, "HEAD", "refs/heads/*")
	if err != nil {
		return "", nil, err
	}
	for line := range strings.Lines(string(out)) {
		left, name, _ := strings.Cut(strings.TrimSpace(line), "\t")
		if target, ok := strings.CutPrefix(left, "ref: refs/heads/"); ok && name == "HEAD" {
			def = target
		} else if short, ok := strings.CutPrefix(name, "refs/heads/"); ok && ValidSHA(left) && CheckRef(name) == nil {
			branches = append(branches, short)
		}
	}
	slices.Sort(branches)
	return def, branches, nil
}
