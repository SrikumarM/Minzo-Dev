// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

// PullRequestComment@1 (docs/tasks/PullRequestComment.md, batch T3-4) posts a comment through the
// host API of a git connection.
func init() {
	taskRunners["PullRequestComment@1"] = runPullRequestComment
}

// runPullRequestComment posts comment on the pull request or issue id of repositoryName, or on
// the run's own pull request when id is empty. An empty comment posts nothing.
func runPullRequestComment(ctx context.Context, s *stepRun) (string, error) {
	repo := inputOr(s, "repositoryName", "$(Build.Repository.Name)")
	h, err := newGitHost(s, "gitConnection", repo)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(s.inputs["id"])
	if id == "" {
		if id, _ = s.j.vars.get("System.PullRequest.PullRequestId"); id == "" {
			return "", fmt.Errorf("id is empty and this is not a pull-request run: set id to the pull request or issue number")
		}
	}
	if n, err := strconv.ParseUint(id, 10, 64); err != nil || n == 0 {
		return "", fmt.Errorf("id '%s' is not a pull request or issue number", id)
	}
	comment := s.inputs["comment"]
	if strings.TrimSpace(comment) == "" {
		s.warn("comment is empty, so nothing was posted")
		return protocol.Succeeded, nil
	}
	var path string
	var body any
	switch h.kind {
	case "github": // the issues API takes pull requests too
		path, body = h.root()+"/issues/"+id+"/comments", map[string]string{"body": comment}
	case "gitlab": // the number is a merge request's iid
		path, body = h.root()+"/merge_requests/"+id+"/notes", map[string]string{"body": comment}
	default: // ms-git-repos: the repository is <project>/<repo> under the organization URL
		project, name, ok := strings.Cut(h.repo, "/")
		if !ok || project == "" || name == "" || strings.Contains(name, "/") {
			return "", fmt.Errorf("repositoryName '%s' is not <project>/<repository>", h.repo)
		}
		path = url.PathEscape(project) + "/_apis/git/repositories/" + url.PathEscape(name) + "/pullRequests/" + id + "/threads?api-version=7.1"
		body = map[string]any{"comments": []any{map[string]any{"parentCommentId": 0, "content": comment, "commentType": 1}}, "status": 1}
	}
	if err := h.call(ctx, http.MethodPost, path, body, nil); err != nil {
		return "", h.denied(err, "pull request/issue "+id, "write comments on")
	}
	s.log(fmt.Sprintf("Posted a comment of %d characters on %s #%s", len([]rune(comment)), h.repo, id))
	return protocol.Succeeded, nil
}
