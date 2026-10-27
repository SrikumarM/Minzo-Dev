// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// gitlabMR is a merge request in gitlab payloads and API answers.
type gitlabMR struct {
	IID             int    `json:"iid"`
	SHA             string `json:"sha"`
	SourceBranch    string `json:"source_branch"`
	TargetBranch    string `json:"target_branch"`
	SourceProjectID int64  `json:"source_project_id"`
	TargetProjectID int64  `json:"target_project_id"`
	Draft           bool   `json:"draft"`
}

func (m gitlabMR) state() PullRequest {
	return PullRequest{Number: m.IID, Head: m.SHA, Source: "refs/heads/" + m.SourceBranch,
		Target: "refs/heads/" + m.TargetBranch, Draft: m.Draft, Fork: m.SourceProjectID != m.TargetProjectID}
}

// parseGitLab reads Push Hook, Tag Push Hook and Merge Request Hook deliveries. A merge request
// event is a sighting of its whole state, except approvals, which change none of it.
func parseGitLab(h http.Header, body []byte) (Delivery, error) {
	d := Delivery{ID: h.Get("Idempotency-Key")}
	if d.ID == "" {
		d.ID = h.Get("X-Gitlab-Event-UUID")
	}
	event := h.Get("X-Gitlab-Event")
	if event != "Push Hook" && event != "Tag Push Hook" && event != "Merge Request Hook" {
		return d, nil
	}
	var e struct {
		Ref     string `json:"ref"`
		Before  string `json:"before"`
		After   string `json:"after"`
		Project struct {
			Path string `json:"path_with_namespace"`
		} `json:"project"`
		MR struct {
			gitlabMR
			Action     string `json:"action"`
			State      string `json:"state"`
			Oldrev     string `json:"oldrev"`
			LastCommit struct {
				ID string `json:"id"`
			} `json:"last_commit"`
		} `json:"object_attributes"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return d, fmt.Errorf("gitlab %s payload: %w", event, err)
	}
	if event != "Merge Request Hook" {
		d.Changes = refChange(e.Project.Path, e.Ref, e.Before, e.After)
		return d, nil
	}
	switch e.MR.Action {
	case "open", "reopen", "update", "close", "merge":
	default:
		return d, nil
	}
	mr := e.MR.gitlabMR
	mr.SHA = e.MR.LastCommit.ID
	d.Changes = pullChange(e.Project.Path, mr.state(), e.MR.Oldrev, e.MR.State == "closed" || e.MR.State == "merged")
	return d, nil
}

// listGitLab reads the open merge requests, following x-next-page to the last page.
func listGitLab(ctx context.Context, hc *http.Client, api *url.URL, path string, auth Auth) (PullList, error) {
	h := http.Header{"Private-Token": {auth.Token}}
	var list PullList
	for page := "1"; page != ""; {
		// The project path is one escaped segment: group%2Fapp.
		u := api.String() + "/projects/" + url.PathEscape(path) + "/merge_requests?state=opened&per_page=100&page=" + url.QueryEscape(page)
		resp, body, err := list.get(ctx, hc, u, h)
		if err != nil {
			return PullList{}, err
		}
		var mrs []gitlabMR
		if err := json.Unmarshal(body, &mrs); err != nil {
			return PullList{}, fmt.Errorf("gitlab merge requests of %s: %w", path, err)
		}
		for _, m := range mrs {
			if s := m.state(); s.valid() {
				list.Pulls = append(list.Pulls, s)
			}
		}
		page = resp.Header.Get("X-Next-Page")
	}
	return list, nil
}
