// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// msgitSplit splits an ms-git-repos repository path into its project and repository names.
func msgitSplit(path string) (project, repo string, err error) {
	project, repo, ok := strings.Cut(strings.Trim(path, "/"), "/")
	if !ok || project == "" || repo == "" || strings.Contains(repo, "/") {
		return "", "", fmt.Errorf("an ms-git-repos repository path is project/repository, not %q (the organization belongs in the connection URL, such as https://dev.azure.com/<organization>)", path)
	}
	return project, repo, nil
}

// msgitPull is a pull request in ms-git-repos payloads and API answers.
type msgitPull struct {
	PullRequestID         int    `json:"pullRequestId"`
	Status                string `json:"status"`
	IsDraft               bool   `json:"isDraft"`
	SourceRefName         string `json:"sourceRefName"`
	TargetRefName         string `json:"targetRefName"`
	LastMergeSourceCommit struct {
		CommitID string `json:"commitId"`
	} `json:"lastMergeSourceCommit"`
	// ForkSource is set for a pull request from a fork.
	ForkSource *struct{} `json:"forkSource"`
}

func (p msgitPull) state() PullRequest {
	return PullRequest{Number: p.PullRequestID, Head: p.LastMergeSourceCommit.CommitID,
		Source: p.SourceRefName, Target: p.TargetRefName, Draft: p.IsDraft}
}

// parseMSGit reads git.push and git.pullrequest.* deliveries. Every pull request event is a
// sighting of its whole state; the host sends no previous head.
func parseMSGit(body []byte) (Delivery, error) {
	var e struct {
		ID        string `json:"id"`
		EventType string `json:"eventType"`
		Resource  struct {
			msgitPull
			RefUpdates []struct {
				Name        string `json:"name"`
				OldObjectID string `json:"oldObjectId"`
				NewObjectID string `json:"newObjectId"`
			} `json:"refUpdates"`
			Repository struct {
				Name    string `json:"name"`
				Project struct {
					Name string `json:"name"`
				} `json:"project"`
			} `json:"repository"`
		} `json:"resource"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return Delivery{}, fmt.Errorf("ms-git-repos payload: %w", err)
	}
	d := Delivery{ID: e.ID}
	repo := e.Resource.Repository.Project.Name + "/" + e.Resource.Repository.Name
	switch e.EventType {
	case "git.push":
		for _, u := range e.Resource.RefUpdates {
			d.Changes = append(d.Changes, refChange(repo, u.Name, u.OldObjectID, u.NewObjectID)...)
		}
	case "git.pullrequest.created", "git.pullrequest.updated", "git.pullrequest.merged":
		// AS14. shortcut: pull requests from forks start no run, build them once the host's
		// pull request refs prove fetchable (TD-31).
		if p := e.Resource.msgitPull; p.ForkSource == nil {
			d.Changes = pullChange(repo, p.state(), "", p.Status != "active")
		}
	}
	return d, nil
}

// msgitPage is the page size of the pull request list.
const msgitPage = 100

// listMSGit reads the active pull requests with $top and $skip until a short page. Pull requests
// from forks are left out (AS14, TD-31).
func listMSGit(ctx context.Context, hc *http.Client, base *url.URL, path string, auth Auth) (PullList, error) {
	project, repo, err := msgitSplit(path)
	if err != nil {
		return PullList{}, err
	}
	u := base.JoinPath(project, "_apis/git/repositories", repo, "pullrequests")
	h := http.Header{"Authorization": {basicAuth("", auth.Token)}}
	var list PullList
	seen := map[int]bool{}
	for skip := 0; ; skip += msgitPage {
		u.RawQuery = fmt.Sprintf("searchCriteria.status=active&$top=%d&$skip=%d&api-version=7.1", msgitPage, skip)
		_, body, err := list.get(ctx, hc, u.String(), h)
		if err != nil {
			return PullList{}, err
		}
		var page struct {
			Value []msgitPull `json:"value"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return PullList{}, fmt.Errorf("ms-git-repos pull requests of %s: %w", path, err)
		}
		for _, p := range page.Value {
			// Offset paging repeats an entry when the list changes between pages.
			if s := p.state(); p.ForkSource == nil && s.valid() && !seen[s.Number] {
				seen[s.Number] = true
				list.Pulls = append(list.Pulls, s)
			}
		}
		if len(page.Value) < msgitPage {
			return list, nil
		}
	}
}
