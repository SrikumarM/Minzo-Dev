// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// repoRoot holds the bare repositories, each at <path>.git.
const repoRoot = "/repos"

type listed struct{ path, branch string }

func listRepos() []listed {
	var out []listed
	filepath.WalkDir(repoRoot, func(p string, d fs.DirEntry, err error) error { //nolint:errcheck // a test tree
		if err != nil || !d.IsDir() || !strings.HasSuffix(p, ".git") {
			return nil
		}
		rel, _ := filepath.Rel(repoRoot, p)
		r := listed{path: strings.TrimSuffix(filepath.ToSlash(rel), ".git"), branch: "main"}
		if head, err := os.ReadFile(filepath.Join(p, "HEAD")); err == nil {
			r.branch = strings.TrimPrefix(strings.TrimSpace(string(head)), "ref: refs/heads/")
		}
		out = append(out, r)
		return fs.SkipDir
	})
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

// serveList answers the repository list call of a host kind and reports whether r was one. It
// takes any credential. github and gitlab page by per_page and page; ms-git-repos answers once.
func serveList(w http.ResponseWriter, r *http.Request) bool {
	kind := map[string]string{"/api/v3/user/repos": "github", "/api/v4/projects": "gitlab", "/_apis/git/repositories": "msgit"}[r.URL.Path]
	if kind == "" {
		return false
	}
	all := listRepos()
	w.Header().Set("Content-Type", "application/json")
	if kind == "msgit" {
		rows := []map[string]any{}
		for _, repo := range all {
			if project, name, ok := strings.Cut(repo.path, "/"); ok && !strings.Contains(name, "/") {
				rows = append(rows, map[string]any{"name": name, "defaultBranch": "refs/heads/" + repo.branch, "project": map[string]string{"name": project}})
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
			rows = append(rows, map[string]any{"full_name": repo.path, "default_branch": repo.branch, "description": nil})
		} else {
			rows = append(rows, map[string]any{"path_with_namespace": repo.path, "default_branch": repo.branch, "description": nil})
		}
	}
	if to < len(all) {
		next := strconv.Itoa(page + 1)
		if kind == "github" {
			w.Header().Set("Link", `<https://githost`+r.URL.Path+`?per_page=`+strconv.Itoa(perPage)+`&page=`+next+`>; rel="next"`)
		} else {
			w.Header().Set("X-Next-Page", next)
		}
	}
	json.NewEncoder(w).Encode(rows) //nolint:errcheck
	return true
}
