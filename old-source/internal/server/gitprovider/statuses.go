// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"strconv"
	"strings"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// The fixed status descriptions (docs/git-hosts.md section 5.1). A description never carries
// variable values, parameters or log text.
const (
	DescQueued              = "Queued"
	DescRunning             = "Running"
	DescSucceeded           = "Succeeded"
	DescSucceededWithIssues = "Succeeded with issues"
	DescFailed              = "Failed: " // followed by the first failed stage by position
	DescCanceled            = "Canceled"
	DescCompileFailed       = "Compile failed"
	DescNeutral             = "No changed path matched the filters"
	DescWaitingForApproval  = "Waiting for approval: " // followed by the environment
	DescWaitingForLock      = "Waiting for lock: "     // followed by the environment
	DescApprovalExpired     = "Approval expired"
)

// maxDescription is the longest description posted, in characters (docs/git-hosts.md section 5.1).
const maxDescription = 140

// reportsStatus reports whether connections of kind have a status API (docs/git-hosts.md section 1).
func reportsStatus(kind string) bool { return kind == GitHub || kind == GitLab || kind == MSGit }

// Recompute computes the one status of pipeline pipelineID on commit sha in tx, by the ownership
// rules of docs/git-hosts.md section 5.3 (KTD15), and upserts its outbox rows: the commit row and,
// on ms-git-repos, one row per open pull request with a result. It writes nothing for an empty
// sha, a connection with reportStatus off, or a kind without a status API. It takes the status
// lock before it reads, so the caller holds the pipeline row (run creation only) and the run rows
// it locks first.
func Recompute(ctx context.Context, tx pgx.Tx, publicURL string, pipelineID int64, sha string) error {
	if sha == "" {
		return nil
	}
	p, err := store.PipelineByID(ctx, tx, pipelineID)
	if err != nil {
		return err
	}
	conn, err := store.ConnectionByID(ctx, tx, p.ConnectionID)
	if err != nil || !conn.ReportStatus || !reportsStatus(conn.Kind) {
		return err
	}
	if err := store.LockStatus(ctx, tx, p.ConnectionID, p.RepositoryID, sha, p.StatusName); err != nil {
		return err
	}
	runs, err := store.StatusRuns(ctx, tx, pipelineID, sha)
	if err != nil {
		return err
	}
	pulls, err := store.OpenPullsAt(ctx, tx, pipelineID, p.RepositoryID, sha)
	if err != nil {
		return err
	}
	prs := pullResults(runs, pulls)
	commit, ok := owner(runs, prs)
	if !ok {
		return nil
	}
	value := func(r result) store.StatusValue {
		state, desc := r.describe()
		if d := []rune(desc); len(d) > maxDescription {
			desc = string(d[:maxDescription])
		}
		v := store.StatusValue{State: state, Description: desc}
		if r.run != nil {
			v.RunID = &r.run.ID
			v.Link = strings.TrimRight(publicURL, "/") + "/runs/" + strconv.FormatInt(r.run.ID, 10)
			if conn.Kind == GitLab {
				v.Ref = gitlabRef(r.run)
			}
		}
		return v
	}
	k := store.StatusKey{ConnectionID: p.ConnectionID, RepositoryID: p.RepositoryID, PipelineID: pipelineID, SHA: sha,
		StatusName: p.StatusName}
	if _, err := store.UpsertStatus(ctx, tx, k, value(commit)); err != nil || conn.Kind != MSGit {
		return err
	}
	// An ms-git-repos pull request status belongs to its pull request: each gets its own result.
	for _, r := range prs {
		k.PullNumber = r.pull
		if _, err := store.UpsertStatus(ctx, tx, k, value(r)); err != nil {
			return err
		}
	}
	return nil
}

// result is a candidate owner of a status: a run, or a pull request's neutral pass when run is nil.
type result struct {
	pull int // the open pull request it is the result of; 0: none
	run  *store.StatusRun
}

// unauthorized reports whether r is a fork pull request run that no user authorized: waiting,
// canceled before authorization or compile-failed. It owns a status only when nothing else on the
// commit has a result, so a fork cannot hold back or fail another pull request's check.
func (r result) unauthorized() bool { return r.run != nil && r.run.Fork && !r.run.Authorized }

// describe returns r's platform state and description (docs/git-hosts.md sections 5.1 and 5.2).
func (r result) describe() (state, desc string) {
	run := r.run
	switch {
	case run == nil:
		return "neutral", DescNeutral
	case run.Status == "queued":
		return "pending", DescQueued
	case run.Status == "running" && run.Wait == "approval":
		return "pending", DescWaitingForApproval + run.WaitEnvironment
	case run.Status == "running" && run.Wait == "lock":
		return "pending", DescWaitingForLock + run.WaitEnvironment
	case run.Status == "running" && !run.Started:
		return "pending", DescQueued
	case run.Status == "running" && run.WaitingReason == "manual":
		return "pending", DescRunning // AE17: a run held by a manual stage reports pending
	case run.Status == "running":
		return "running", DescRunning
	}
	switch {
	case run.Result == "Canceled":
		return "canceled", DescCanceled
	case run.Pull != 0 && run.ApprovalExpired:
		return "failed", DescApprovalExpired
	case run.Result == "Succeeded":
		return "succeeded", DescSucceeded
	case run.Result == "SucceededWithIssues":
		return "succeeded", DescSucceededWithIssues
	case !run.Compiled:
		return "failed", DescCompileFailed
	case run.FailedStage != "":
		return "failed", DescFailed + run.FailedStage
	}
	return "failed", "Failed" // failed outside its stages, such as an internal scheduler error
}

// rank orders results worst first: failed and canceled, then pending and running, then succeeded
// and neutral.
func (r result) rank() int {
	switch state, _ := r.describe(); state {
	case "failed", "canceled":
		return 0
	case "pending", "running":
		return 1
	}
	return 2
}

// pullResults returns, by number, the result of each open pull request that has one: its newest
// pull request run on the commit, or its neutral pass when that is newer. runs are newest first.
func pullResults(runs []store.StatusRun, pulls []store.OpenPull) []result {
	var out []result
	for _, op := range pulls {
		r := result{pull: op.Number}
		for i := range runs {
			if runs[i].Pull == op.Number {
				r.run = &runs[i]
				break
			}
		}
		switch {
		case op.NeutralAt != nil && (r.run == nil || op.NeutralAt.After(r.run.CreatedAt)):
			r.run = nil
		case r.run == nil:
			continue
		}
		out = append(out, r)
	}
	return out
}

// owner returns the result that owns the commit status: the worst pull request result, else the
// newest run, a fork run that no user authorized coming last. ok is false when nothing has a result.
func owner(runs []store.StatusRun, prs []result) (r result, ok bool) {
	var authorized []result
	for _, r := range prs {
		if !r.unauthorized() {
			authorized = append(authorized, r)
		}
	}
	if len(authorized) > 0 {
		return worst(authorized), true
	}
	for i := range runs {
		if r := (result{run: &runs[i]}); !r.unauthorized() {
			return r, true
		}
	}
	if len(prs) > 0 {
		return worst(prs), true
	}
	if len(runs) > 0 {
		return result{run: &runs[0]}, true
	}
	return result{}, false
}

// worst returns the worst of rs, the lowest pull request number among equals.
func worst(rs []result) result {
	w := rs[0]
	for _, r := range rs[1:] {
		if r.rank() < w.rank() {
			w = r
		}
	}
	return w
}

// gitlabRef returns the ref GitLab files run's status under: the branch or tag name, not the full
// ref, so the external pipeline matches the merge request's source branch (docs/git-hosts.md
// section 6).
func gitlabRef(run *store.StatusRun) string {
	ref := run.SourceBranch
	if run.Pull != 0 {
		ref = run.PullSource
	}
	return strings.TrimPrefix(strings.TrimPrefix(ref, "refs/heads/"), "refs/tags/")
}
