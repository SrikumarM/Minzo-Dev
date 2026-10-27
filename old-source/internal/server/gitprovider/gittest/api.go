// SPDX-License-Identifier: Apache-2.0

package gittest

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// The repository list endpoints of the three host kinds, served from the bare repositories under
// Root. They take paging as the hosts do: github and gitlab by per_page and page (a Link header
// and X-Next-Page announce the next page), ms-git-repos in one answer.

// SetAPIToken makes the list endpoints refuse a call that does not carry token the way each kind
// sends it (Bearer, Private-Token, Basic with an empty user name). Empty accepts any call.
func (s *Server) SetAPIToken(token string) {
	s.mu.Lock()
	s.apiToken = token
	s.mu.Unlock()
}

// LimitAPI makes the list endpoints answer 429 with Retry-After while on is true.
func (s *Server) LimitAPI(on bool) {
	s.mu.Lock()
	s.limited = on
	s.mu.Unlock()
}

type listedRepo struct{ path, branch, description string }

// listRepos returns the bare repositories under Root in path order.
func (s *Server) listRepos() []listedRepo {
	var out []listedRepo
	filepath.WalkDir(s.Root, func(p string, d fs.DirEntry, err error) error { //nolint:errcheck // a test tree
		if err != nil || !d.IsDir() || !strings.HasSuffix(p, ".git") {
			return nil
		}
		rel, _ := filepath.Rel(s.Root, p)
		r := listedRepo{path: strings.TrimSuffix(filepath.ToSlash(rel), ".git"), branch: "main"}
		if head, err := os.ReadFile(filepath.Join(p, "HEAD")); err == nil {
			r.branch = strings.TrimPrefix(strings.TrimSpace(string(head)), "ref: refs/heads/")
		}
		if text, err := os.ReadFile(filepath.Join(p, "description")); err == nil && !strings.HasPrefix(string(text), "Unnamed") {
			r.description = strings.TrimSpace(string(text))
		}
		out = append(out, r)
		return fs.SkipDir
	})
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

// serveAPI answers a repository list call and reports whether r was one.
func (s *Server) serveAPI(w http.ResponseWriter, r *http.Request) bool {
	var kind string
	switch r.URL.Path {
	case "/api/v3/user/repos":
		kind = "github"
	case "/api/v4/projects":
		kind = "gitlab"
	case "/_apis/git/repositories":
		kind = "msgit"
	default:
		return false
	}
	s.mu.Lock()
	limited, token := s.limited, s.apiToken
	s.mu.Unlock()
	if limited {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "rate limited", http.StatusTooManyRequests)
		return true
	}
	if t := token; t != "" {
		_, pass, basic := r.BasicAuth()
		ok := map[string]bool{
			"github": r.Header.Get("Authorization") == "Bearer "+t,
			"gitlab": r.Header.Get("Private-Token") == t,
			"msgit":  basic && pass == t,
		}[kind]
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return true
		}
	}
	all := s.listRepos()
	w.Header().Set("Content-Type", "application/json")
	if kind == "msgit" {
		type project struct {
			Name string `json:"name"`
		}
		type row struct {
			Name          string  `json:"name"`
			DefaultBranch string  `json:"defaultBranch"`
			Project       project `json:"project"`
		}
		rows := []row{}
		for _, repo := range all {
			if proj, name, ok := strings.Cut(repo.path, "/"); ok && !strings.Contains(name, "/") {
				rows = append(rows, row{name, "refs/heads/" + repo.branch, project{proj}})
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"count": len(rows), "value": rows}) //nolint:errcheck
		return true
	}
	perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if perPage < 1 {
		perPage = 30
	}
	page = max(page, 1)
	from := min((page-1)*perPage, len(all))
	to := min(from+perPage, len(all))
	rows := []map[string]any{}
	for _, repo := range all[from:to] {
		if kind == "github" {
			rows = append(rows, map[string]any{"full_name": repo.path, "default_branch": repo.branch, "description": nilIfEmpty(repo.description)})
		} else {
			rows = append(rows, map[string]any{"path_with_namespace": repo.path, "default_branch": repo.branch, "description": nilIfEmpty(repo.description)})
		}
	}
	if to < len(all) {
		if kind == "github" {
			w.Header().Set("Link", fmt.Sprintf(`<%s%s?per_page=%d&page=%d>; rel="next"`, s.URL, r.URL.Path, perPage, page+1))
		} else {
			w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
		}
	}
	json.NewEncoder(w).Encode(rows) //nolint:errcheck
	return true
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
