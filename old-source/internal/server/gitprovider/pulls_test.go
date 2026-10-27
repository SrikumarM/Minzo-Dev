// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"
	"time"
)

// fakeAPI serves handler over TLS and returns its URL and a client that trusts it.
func fakeAPI(t *testing.T, handler http.HandlerFunc) (string, *http.Client) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	return srv.URL, srv.Client()
}

func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Error(err)
	}
}

func githubPR(n int, fork bool) map[string]any {
	headRepo := "acme/app"
	if fork {
		headRepo = "outsider/app"
	}
	return map[string]any{
		"number": n, "state": "open", "draft": n == 2,
		"head": map[string]any{"ref": fmt.Sprintf("f%d", n), "sha": shaC, "repo": map[string]any{"full_name": headRepo}},
		"base": map[string]any{"ref": "main", "sha": shaB, "repo": map[string]any{"full_name": "acme/app"}},
	}
}

func TestGitHubPullsFollowLink(t *testing.T) {
	var base string
	base, client := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/repos/acme/app/pulls" || r.URL.Query().Get("state") != "open" ||
			r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("Accept") != "application/vnd.github+json" {
			t.Errorf("unexpected request %s %v", r.URL, r.Header)
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page == 0 {
			page = 1
		}
		if page < 3 {
			w.Header().Set("Link", fmt.Sprintf(`<%s/api/v3/repos/acme/app/pulls?state=open&page=%d>; rel="next", <%s/api/v3/repos/acme/app/pulls?state=open&page=3>; rel="last"`, base, page+1, base))
		}
		w.Header().Set("ETag", `"page-etag"`)
		writeJSON(t, w, []any{githubPR(page, page == 3)})
	})
	list, err := ListPulls(context.Background(), client, GitHub, base, "acme/app", Auth{Token: "tok"}, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []PullRequest{
		{Number: 1, Head: shaC, Source: "refs/heads/f1", Target: "refs/heads/main"},
		{Number: 2, Head: shaC, Source: "refs/heads/f2", Target: "refs/heads/main", Draft: true},
		{Number: 3, Head: shaC, Source: "refs/heads/f3", Target: "refs/heads/main", Fork: true},
	}
	if !reflect.DeepEqual(list.Pulls, want) {
		t.Errorf("pulls = %+v, want %+v", list.Pulls, want)
	}
	if list.ETag != "" {
		t.Errorf("ETag %q kept for a list of several pages", list.ETag)
	}
}

func TestGitHubPullsETag(t *testing.T) {
	base, client := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		writeJSON(t, w, []any{githubPR(1, false)})
	})
	ctx := context.Background()
	list, err := ListPulls(ctx, client, GitHub, base, "acme/app", Auth{Token: "tok"}, "")
	if err != nil || list.ETag != `"v1"` || len(list.Pulls) != 1 || list.NotModified {
		t.Fatalf("first read = %+v, %v", list, err)
	}
	list, err = ListPulls(ctx, client, GitHub, base, "acme/app", Auth{Token: "tok"}, `"v1"`)
	if err != nil || !list.NotModified || list.Pulls != nil {
		t.Errorf("read with the ETag = %+v, %v; want not modified", list, err)
	}
}

func TestGitHubPullsRateLimited(t *testing.T) {
	base, client := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Ratelimit-Remaining", "0")
		w.Header().Set("X-Ratelimit-Reset", "1793000000")
		http.Error(w, `{"message": "API rate limit exceeded"}`, http.StatusForbidden)
	})
	_, err := ListPulls(context.Background(), client, GitHub, base, "acme/app", Auth{Token: "tok"}, "")
	var rl *RateLimitError
	if !errors.As(err, &rl) || !rl.Until.Equal(time.Unix(1793000000, 0)) {
		t.Errorf("err = %v, want rate limited until x-ratelimit-reset", err)
	}
}

func TestGitHubPullsForbidden(t *testing.T) {
	base, client := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message": "Resource not accessible"}`, http.StatusForbidden)
	})
	_, err := ListPulls(context.Background(), client, GitHub, base, "acme/app", Auth{Token: "tok"}, "")
	var rl *RateLimitError
	if err == nil || errors.As(err, &rl) {
		t.Errorf("err = %v, want a plain error", err)
	}
}

func TestGitLabPulls(t *testing.T) {
	base, client := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/api/v4/projects/acme%2Fapp/merge_requests" || r.URL.Query().Get("state") != "opened" ||
			r.Header.Get("Private-Token") != "tok" {
			t.Errorf("unexpected request %s %v", r.URL, r.Header)
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		page = max(page, 1)
		if page < 3 {
			w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
		} else {
			w.Header().Set("X-Next-Page", "")
		}
		writeJSON(t, w, []any{map[string]any{
			"iid": page + 9, "sha": shaC, "source_branch": "feature", "target_branch": "main",
			"source_project_id": 15 + page/3, "target_project_id": 15, "draft": false,
		}})
	})
	list, err := ListPulls(context.Background(), client, GitLab, base, "acme/app", Auth{Token: "tok"}, "")
	want := []PullRequest{
		{Number: 10, Head: shaC, Source: "refs/heads/feature", Target: "refs/heads/main"},
		{Number: 11, Head: shaC, Source: "refs/heads/feature", Target: "refs/heads/main"},
		{Number: 12, Head: shaC, Source: "refs/heads/feature", Target: "refs/heads/main", Fork: true},
	}
	if err != nil || !reflect.DeepEqual(list.Pulls, want) {
		t.Errorf("pulls = %+v, %v; want %+v", list.Pulls, err, want)
	}
}

// A repository path written with .git, as clone URLs often are, names the project without it.
func TestPullsPathWithDotGit(t *testing.T) {
	for kind, want := range map[string]string{
		GitHub: "/api/v3/repos/acme/app/pulls",
		GitLab: "/api/v4/projects/acme%2Fapp/merge_requests",
	} {
		base, client := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.EscapedPath() != want {
				t.Errorf("%s: path %s, want %s", kind, r.URL.EscapedPath(), want)
			}
			w.Write([]byte("[]"))
		})
		if _, err := ListPulls(context.Background(), client, kind, base, "acme/app.git", Auth{Token: "tok"}, ""); err != nil {
			t.Errorf("%s: %v", kind, err)
		}
	}
}

func TestGitLabPullsRateLimited(t *testing.T) {
	base, client := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30")
		http.Error(w, "Retry later", http.StatusTooManyRequests)
	})
	start := time.Now()
	_, err := ListPulls(context.Background(), client, GitLab, base, "acme/app", Auth{Token: "tok"}, "")
	var rl *RateLimitError
	if !errors.As(err, &rl) || rl.Until.Before(start.Add(30*time.Second)) || rl.Until.After(time.Now().Add(30*time.Second)) {
		t.Errorf("err = %v, want rate limited for 30 s", err)
	}
}

func TestMSGitPulls(t *testing.T) {
	base, client := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/acme/Platform/_apis/git/repositories/app/pullrequests" || q.Get("searchCriteria.status") != "active" ||
			q.Get("$top") != "100" || q.Get("api-version") != "7.1" || r.Header.Get("Authorization") != "Basic "+"OnRvaw==" {
			t.Errorf("unexpected request %s %v", r.URL, r.Header)
		}
		skip, _ := strconv.Atoi(q.Get("$skip"))
		var value []any
		for n := skip + 1; n <= min(skip+100, 101); n++ {
			pr := map[string]any{
				"pullRequestId": n, "status": "active", "isDraft": n == 5,
				"sourceRefName": "refs/heads/f", "targetRefName": "refs/heads/main",
				"lastMergeSourceCommit": map[string]any{"commitId": shaC},
			}
			if n == 7 {
				pr["forkSource"] = map[string]any{"repository": map[string]any{"name": "app"}}
			}
			value = append(value, pr)
		}
		if skip == 100 {
			w.Header().Set("Retry-After", "10")
		}
		writeJSON(t, w, map[string]any{"value": value, "count": len(value)})
	})
	start := time.Now()
	list, err := ListPulls(context.Background(), client, MSGit, base+"/acme", "Platform/app", Auth{Token: "tok"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Pulls) != 100 || list.Pulls[0].Number != 1 || list.Pulls[99].Number != 101 {
		t.Fatalf("got %d pulls, want 1 to 101 without the fork", len(list.Pulls))
	}
	for _, p := range list.Pulls {
		if p.Number == 7 || p.Draft != (p.Number == 5) || p.Head != shaC || p.Source != "refs/heads/f" {
			t.Errorf("unexpected pull %+v", p)
		}
	}
	if list.RetryAt.Before(start.Add(10 * time.Second)) {
		t.Errorf("RetryAt = %v, want 10 s from Retry-After on a 200", list.RetryAt)
	}
}
