// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// TestPostStatus covers docs/git-hosts.md section 6: each kind posts to its documented path with
// its auth header, agenthall/<statusName> as name or context, the run link and the description.
func TestPostStatus(t *testing.T) {
	sha := shaA
	desc := "Failed: " + strings.Repeat("é", 132) // 140 characters, cut by status ownership
	link := "https://ci.example/runs/7"
	for _, c := range []struct {
		name, kind, connURL string
		s                   HostStatus
		url, header, value  string
		body                map[string]any
	}{
		{"github", GitHub, "https://github.com", HostStatus{SHA: sha, Name: "app", State: "failure", Description: desc, Link: link},
			"https://api.github.com/repos/team/app/statuses/" + sha, "Authorization", "Bearer " + testToken,
			map[string]any{"state": "failure", "target_url": link, "description": desc, "context": "agenthall/app"}},
		{"github enterprise", GitHub, "https://git.example/", HostStatus{SHA: sha, Name: "app", State: "success", Description: DescNeutral},
			"https://git.example/api/v3/repos/team/app/statuses/" + sha, "Authorization", "Bearer " + testToken,
			map[string]any{"state": "success", "description": DescNeutral, "context": "agenthall/app"}},
		{"gitlab", GitLab, "https://git.example", HostStatus{SHA: sha, Name: "app", State: "running", Description: desc, Link: link,
			Ref: "feature"},
			"https://git.example/api/v4/projects/team%2Fapp/statuses/" + sha, "Private-Token", testToken,
			map[string]any{"state": "running", "name": "agenthall/app", "target_url": link, "description": desc, "ref": "feature"}},
		{"ms-git-repos commit", MSGit, "https://git.example/acme", HostStatus{SHA: sha, Name: "app", State: "failed", Description: desc,
			Link: link},
			"https://git.example/acme/team/_apis/git/repositories/app/commits/" + sha + "/statuses?api-version=7.1", "Authorization",
			basicAuth("", testToken),
			map[string]any{"state": "failed", "description": desc, "targetUrl": link,
				"context": map[string]any{"genre": "agenthall", "name": "app"}}},
		{"ms-git-repos pull request", MSGit, "https://git.example/acme", HostStatus{SHA: sha, Pull: 7, Name: "app", State: "pending",
			Description: DescQueued, Link: link},
			"https://git.example/acme/team/_apis/git/repositories/app/pullRequests/7/statuses?api-version=7.1", "Authorization",
			basicAuth("", testToken),
			map[string]any{"state": "pending", "description": DescQueued, "targetUrl": link,
				"context": map[string]any{"genre": "agenthall", "name": "app"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got *http.Request
			var body map[string]any
			hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				got = r
				b, _ := io.ReadAll(r.Body)
				if err := json.Unmarshal(b, &body); err != nil {
					t.Errorf("body %s: %v", b, err)
				}
				rec := httptest.NewRecorder()
				rec.WriteHeader(http.StatusCreated)
				return rec.Result(), nil
			})}
			if err := PostStatus(context.Background(), hc, c.kind, c.connURL, "team/app", Auth{Token: testToken}, c.s); err != nil {
				t.Fatal(err)
			}
			if got.Method != http.MethodPost || got.URL.String() != c.url || got.Header.Get(c.header) != c.value ||
				got.Header.Get("Content-Type") != "application/json" {
				t.Errorf("%s %s with %v, want POST %s with %s %q", got.Method, got.URL, got.Header, c.url, c.header, c.value)
			}
			if !reflect.DeepEqual(body, c.body) {
				t.Errorf("body %v, want %v", body, c.body)
			}
		})
	}
}

// TestHostStates covers the state table of docs/git-hosts.md section 6.
func TestHostStates(t *testing.T) {
	want := map[string][3]string{ // github, gitlab, ms-git-repos
		"pending":   {"pending", "pending", "pending"},
		"running":   {"pending", "running", "pending"},
		"succeeded": {"success", "success", "succeeded"},
		"failed":    {"failure", "failed", "failed"},
		"canceled":  {"error", "canceled", "error"},
		"neutral":   {"success", "success", "notApplicable"},
	}
	for state, w := range want {
		for i, kind := range []string{GitHub, GitLab, MSGit} {
			if got := hostStates[kind][state]; got != w[i] {
				t.Errorf("%s %s = %q, want %q", kind, state, got, w[i])
			}
		}
	}
}
