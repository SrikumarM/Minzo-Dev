// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
)

// listHost serves four repositories and the list endpoints, which want token.
func listHost(t *testing.T) *gittest.Server {
	t.Helper()
	srv := gittest.New(t, "")
	srv.SetAPIToken("tok")
	for _, name := range []string{"team/api", "team/web", "ops/tools", "ops/Docs"} {
		srv.Repo(t, name)
	}
	if err := os.WriteFile(filepath.Join(srv.Root, "team/web.git/description"), []byte("The storefront\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return srv
}

func TestListRepositoriesEveryKindPages(t *testing.T) {
	srv := listHost(t)
	want1 := []Repo{{Path: "ops/Docs", DefaultBranch: "main"}, {Path: "ops/tools", DefaultBranch: "main"}}
	want2 := []Repo{{Path: "team/api", DefaultBranch: "main"}, {Path: "team/web", DefaultBranch: "main", Description: "The storefront"}}
	for _, kind := range []string{GitHub, GitLab, MSGit} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			p1, err := ListRepositories(ctx, srv.Client(), kind, srv.URL, Auth{Token: "tok"}, "", "", 2)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(p1.Items, want1) || p1.Next != "2" {
				t.Errorf("page 1 = %+v, want %+v and next 2", p1, want1)
			}
			p2, err := ListRepositories(ctx, srv.Client(), kind, srv.URL, Auth{Token: "tok"}, "", p1.Next, 2)
			if err != nil {
				t.Fatal(err)
			}
			// ms-git-repos has no descriptions in its list.
			w := append([]Repo(nil), want2...)
			if kind == MSGit {
				w[1].Description = ""
			}
			if !reflect.DeepEqual(p2.Items, w) || p2.Next != "" {
				t.Errorf("page 2 = %+v, want %+v and no next", p2, w)
			}
		})
	}
}

func TestListRepositoriesFilter(t *testing.T) {
	srv := listHost(t)
	for _, c := range []struct {
		query string
		want  []string
	}{
		{"TEAM", []string{"team/api", "team/web"}}, // case-insensitive, over host pages of 100
		{"docs", []string{"ops/Docs"}},
		{"storefront", []string{"team/web"}}, // the description counts
		{"nothing", nil},
	} {
		for _, kind := range []string{GitHub, GitLab, MSGit} {
			page, err := ListRepositories(context.Background(), srv.Client(), kind, srv.URL, Auth{Token: "tok"}, c.query, "", 25)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range page.Items {
				got = append(got, r.Path)
			}
			if kind == MSGit && c.query == "storefront" { // no descriptions on that host
				continue
			}
			if !reflect.DeepEqual(got, c.want) || page.Next != "" {
				t.Errorf("%s query %q = %v next %q, want %v", kind, c.query, got, page.Next, c.want)
			}
		}
	}
}

// A filter that matches nothing reads 5 host pages of 100 and hands back the cursor of the sixth.
func TestListRepositoriesFilterScanIsBounded(t *testing.T) {
	var calls int
	var base string
	base, client := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Get("per_page") != "100" {
			t.Errorf("per_page = %q, want 100 while filtering", r.URL.Query().Get("per_page"))
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		rows := make([]map[string]any, 100)
		for i := range rows {
			rows[i] = map[string]any{"full_name": fmt.Sprintf("acme/r%d-%d", page, i), "default_branch": "main"}
		}
		if page == 3 {
			rows[7]["full_name"] = "acme/needle"
		}
		w.Header().Set("Link", `<`+base+`/api/v3/user/repos?page=next>; rel="next"`)
		writeJSON(t, w, rows)
	})
	page, err := ListRepositories(context.Background(), client, GitHub, base, Auth{Token: "tok"}, "needle", "", 25)
	if err != nil || calls != 5 || page.Next != "6" || len(page.Items) != 1 || page.Items[0].Path != "acme/needle" {
		t.Errorf("page = %+v, err %v after %d calls; want the match, next 6, 5 calls", page, err, calls)
	}
	calls = 0
	page, err = ListRepositories(context.Background(), client, GitHub, base, Auth{Token: "tok"}, "needle", "2", 1)
	if err != nil || calls != 2 || page.Next != "4" || len(page.Items) != 1 {
		t.Errorf("from cursor 2 with limit 1: %+v, err %v after %d calls; want to stop after the page with the match", page, err, calls)
	}
}

func TestListRepositoriesRateLimited(t *testing.T) {
	srv := listHost(t)
	srv.LimitAPI(true)
	for _, kind := range []string{GitHub, GitLab, MSGit} {
		_, err := ListRepositories(context.Background(), srv.Client(), kind, srv.URL, Auth{Token: "tok"}, "", "", 10)
		var rl *RateLimitError
		if !errors.As(err, &rl) || time.Until(rl.Until) < 50*time.Second {
			t.Errorf("%s: err = %v, want a rate limit of about 60 s", kind, err)
		}
	}
}

func TestListRepositoriesRefusals(t *testing.T) {
	srv := listHost(t)
	ctx := context.Background()
	if _, err := ListRepositories(ctx, srv.Client(), GenericGit, srv.URL, Auth{}, "", "", 10); err == nil {
		t.Error("generic-git listed repositories")
	}
	for _, cursor := range []string{"0", "-1", "x", "1.5"} {
		if _, err := ListRepositories(ctx, srv.Client(), GitHub, srv.URL, Auth{Token: "tok"}, "", cursor, 10); err == nil {
			t.Errorf("cursor %q was accepted", cursor)
		}
	}
	for _, kind := range []string{GitHub, GitLab, MSGit} {
		_, err := ListRepositories(ctx, srv.Client(), kind, srv.URL, Auth{Token: "wrong"}, "", "", 10)
		var rl *RateLimitError
		if err == nil || errors.As(err, &rl) {
			t.Errorf("%s with a wrong token: err = %v, want a plain error", kind, err)
		}
	}
	if _, err := ListRepositories(ctx, srv.Client(), GitHub, "http://insecure.example", Auth{Token: "tok"}, "", "", 10); err == nil {
		t.Error("an http connection URL was accepted")
	}
}

func TestListRepositoriesDropsUnusablePaths(t *testing.T) {
	base, client := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []map[string]any{{"full_name": "acme/ok", "default_branch": "main"}, {"full_name": "../escape", "default_branch": "main"}})
	})
	page, err := ListRepositories(context.Background(), client, GitHub, base, Auth{Token: "tok"}, "", "", 10)
	if err != nil || len(page.Items) != 1 || page.Items[0].Path != "acme/ok" {
		t.Errorf("page = %+v, err %v; want acme/ok only", page, err)
	}
}

func TestFetchBranchBringsOnlyThatBranch(t *testing.T) {
	srv := gittest.New(t, "")
	repo := srv.Repo(t, "team/app")
	repo.Commit("main", "zero", map[string]string{"a.yml": "0"})
	shaMain := repo.Commit("main", "one", map[string]string{"a.yml": "a"})
	repo.Commit("other", "two", map[string]string{"b.yml": "b"})
	remote, err := NewRemote(GenericGit, srv.URL, "team/app", Auth{})
	if err != nil {
		t.Fatal(err)
	}
	m := (&Mirrors{Dir: t.TempDir(), CAFile: srv.CAFile}).Mirror(1, remote)
	if err := m.FetchBranch(context.Background(), "main"); err != nil {
		t.Fatal(err)
	}
	got, err := m.Branches(context.Background())
	if err != nil || !reflect.DeepEqual(got, map[string]string{"refs/heads/main": shaMain}) {
		t.Errorf("branches = %v, %v; want main only", got, err)
	}
	if n, err := m.git(context.Background(), nil, "rev-list", "--count", "refs/heads/main"); err != nil || strings.TrimSpace(string(n)) != "1" {
		t.Errorf("history of a fetched branch = %q, %v; want the newest commit only", n, err)
	}
	if err := m.FetchBranch(context.Background(), "bad..name"); err == nil {
		t.Error("a bad branch name was fetched")
	}
}

func TestFetchBranchTreeReadsOnlyWhatItNeeds(t *testing.T) {
	const auth = "Basic dTpw"
	srv := gittest.New(t, auth)
	repo := srv.Repo(t, "team/app")
	sha := repo.Commit("main", "one", map[string]string{"ci/a.yml": "a: 1\n", "big.bin": strings.Repeat("x", 1<<20)})
	remote, err := NewRemote(GenericGit, srv.URL, "team/app", Auth{Username: "u", Password: "p"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	m := (&Mirrors{Dir: t.TempDir(), CAFile: srv.CAFile}).Mirror(1, remote)
	if err := m.FetchBranchTree(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	// Folders arrive; file contents do not.
	missing, err := m.ms.runEnv(ctx, m.Path, "", []string{"GIT_NO_LAZY_FETCH=1"}, nil, "rev-list", "--objects", "--missing=print", "refs/heads/main")
	if err != nil || strings.Count("\n"+string(missing), "\n?") != 2 {
		t.Errorf("missing objects after the tree fetch = %q, %v; want both files", missing, err)
	}
	if files, err := m.YAMLFiles(ctx, sha, 10); err != nil || !reflect.DeepEqual(files, []string{"ci/a.yml"}) {
		t.Errorf("YAMLFiles = %v, %v", files, err)
	}
	// A read fetches that one file, with the connection's credential.
	if body, err := m.ReadFile(ctx, sha, "ci/a.yml"); err != nil || string(body) != "a: 1\n" {
		t.Fatalf("ReadFile = %q, %v", body, err)
	}
	if missing, _ := m.ms.runEnv(ctx, m.Path, "", []string{"GIT_NO_LAZY_FETCH=1"}, nil, "rev-list", "--objects", "--missing=print", "refs/heads/main"); strings.Count("\n"+string(missing), "\n?") != 1 {
		t.Errorf("after one read %q; want only big.bin missing", missing)
	}
}

func TestHeads(t *testing.T) {
	srv := gittest.New(t, "")
	repo := srv.Repo(t, "team/app")
	repo.Commit("zeta", "z", map[string]string{"a": "a"})
	repo.Commit("main", "m", map[string]string{"a": "a"})
	repo.Commit("alpha", "a", map[string]string{"a": "a"})
	repo.Tag("v1", repo.Commit("alpha", "t", map[string]string{"a": "b"}))
	remote, err := NewRemote(GenericGit, srv.URL, "team/app", Auth{})
	if err != nil {
		t.Fatal(err)
	}
	ms := &Mirrors{Dir: t.TempDir(), CAFile: srv.CAFile}
	def, branches, err := ms.Mirror(0, remote).Heads(context.Background())
	if err != nil || def != "main" || !reflect.DeepEqual(branches, []string{"alpha", "main", "zeta"}) {
		t.Errorf("heads = %q %v, %v; want main, the branches sorted and no tag", def, branches, err)
	}
	empty, err := NewRemote(GenericGit, srv.URL, "team/none", Auth{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ms.Mirror(0, empty).Heads(context.Background()); err == nil {
		t.Error("a repository that does not exist has heads")
	}
}
