// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// githubPull is a pull request in github payloads and API answers.
type githubPull struct {
	Number int          `json:"number"`
	State  string       `json:"state"`
	Draft  bool         `json:"draft"`
	Head   githubBranch `json:"head"`
	Base   githubBranch `json:"base"`
}

type githubBranch struct {
	Ref  string `json:"ref"`
	SHA  string `json:"sha"`
	Repo *struct {
		FullName string `json:"full_name"`
	} `json:"repo"`
}

func (p githubPull) state() PullRequest {
	// A deleted fork has no head repository.
	fork := p.Head.Repo == nil || p.Base.Repo == nil || !strings.EqualFold(p.Head.Repo.FullName, p.Base.Repo.FullName)
	return PullRequest{Number: p.Number, Head: p.Head.SHA, Source: "refs/heads/" + p.Head.Ref,
		Target: "refs/heads/" + p.Base.Ref, Draft: p.Draft, Fork: fork}
}

// parseGitHub reads push and pull_request events. A pull request event is a sighting of its whole
// state when its action can change the head, the draft flag, the target or whether it is open.
func parseGitHub(h http.Header, body []byte) (Delivery, error) {
	d := Delivery{ID: h.Get("X-GitHub-Delivery")}
	event := h.Get("X-GitHub-Event")
	if event != "push" && event != "pull_request" {
		return d, nil
	}
	var e struct {
		Ref         string     `json:"ref"`
		Before      string     `json:"before"`
		After       string     `json:"after"`
		Action      string     `json:"action"`
		PullRequest githubPull `json:"pull_request"`
		Changes     struct {
			Base json.RawMessage `json:"base"`
		} `json:"changes"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return d, fmt.Errorf("github %s payload: %w", event, err)
	}
	if event == "push" {
		d.Changes = refChange(e.Repository.FullName, e.Ref, e.Before, e.After)
		return d, nil
	}
	switch e.Action {
	case "edited":
		if e.Changes.Base == nil {
			return d, nil
		}
	case "opened", "reopened", "synchronize", "closed", "ready_for_review", "converted_to_draft":
	default:
		return d, nil
	}
	before := ""
	if e.Action == "synchronize" {
		before = e.Before
	}
	d.Changes = pullChange(e.Repository.FullName, e.PullRequest.state(), before, e.PullRequest.State == "closed")
	return d, nil
}

// listGitHub reads the open pull requests, following Link to the last page. Only the first page
// is sent If-None-Match, so a 304 means a list of one page is unchanged.
func listGitHub(ctx context.Context, hc *http.Client, api *url.URL, path string, auth Auth, etag string) (PullList, error) {
	u := api.JoinPath("repos", path, "pulls")
	u.RawQuery = "state=open&per_page=100"
	h := http.Header{
		"Accept":               {"application/vnd.github+json"},
		"X-Github-Api-Version": {"2022-11-28"},
		"Authorization":        {"Bearer " + auth.Token},
	}
	if etag != "" {
		h.Set("If-None-Match", etag)
	}
	var list PullList
	for page, next := 1, u.String(); next != ""; page++ {
		resp, body, err := list.get(ctx, hc, next, h)
		if err != nil {
			return PullList{}, err
		}
		if resp.StatusCode == http.StatusNotModified {
			return PullList{NotModified: true, ETag: etag, RetryAt: list.RetryAt}, nil
		}
		var pulls []githubPull
		if err := json.Unmarshal(body, &pulls); err != nil {
			return PullList{}, fmt.Errorf("github pull requests of %s: %w", path, err)
		}
		for _, p := range pulls {
			if s := p.state(); s.valid() {
				list.Pulls = append(list.Pulls, s)
			}
		}
		if next, err = nextLink(resp.Header.Get("Link"), api); err != nil {
			return PullList{}, err
		}
		if page == 1 && next == "" {
			list.ETag = resp.Header.Get("ETag")
		}
		h.Del("If-None-Match")
	}
	return list, nil
}

var linkNext = regexp.MustCompile(`<([^>]*)>\s*;\s*rel="next"`)

// nextLink returns the rel="next" URL of a Link header, or "". It must stay on the API's host,
// because the token goes with it.
func nextLink(link string, api *url.URL) (string, error) {
	m := linkNext.FindStringSubmatch(link)
	if m == nil {
		return "", nil
	}
	u, err := url.Parse(m[1])
	if err != nil || u.Scheme != api.Scheme || u.Host != api.Host {
		return "", fmt.Errorf("github next page %q is not on %s", m[1], api.Host)
	}
	return u.String(), nil
}
